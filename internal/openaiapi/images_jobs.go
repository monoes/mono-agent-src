package openaiapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/apikeys"
)

// Image jobs: a client that cannot hold a connection open for as long as a runtime
// takes to make an image (a proxy that cuts a request after 100 seconds, say) asks for
// the answer later. POST /v1/images/generations with the header "Prefer: respond-async"
// is answered at once, 202 with a job id; GET /v1/images/jobs/{id} says whether the
// turn is still running and, when it is over, holds what the request would have been
// answered with. A job belongs to the key that made it. DELETE on the same URL ends a running job and
// forgets a finished one; the turn of a job also ends when its key is revoked.
//
// Usage: a finished job's answer carries its usage (tokens, cost) on every read. It is
// the usage of the job, not of the poll: a client or billing tool that sums poll
// responses must count each job id once. A turn that ended without the runtime
// reporting its usage (cancelled, timed out) reports none, so cost can under-count.
const (
	// maxImageJobs bounds the jobs kept, finished ones and running ones together.
	maxImageJobs = 64
	// maxJobBytes bounds the images that finished jobs hold in memory. The most held at
	// rest is this plus the newest job (4 images of 20 MiB), and while turns run the
	// images they are about to hand over come on top (MaxConcurrent of those).
	maxJobBytes = 128 << 20
	// maxJobsPerKey is how many jobs one key may have kept before its own oldest finished
	// ones are dropped to make room. Under count or byte pressure the keys over it lose
	// theirs first, so a key that keeps submitting cannot push another key's results out
	// before their TTL while that key stays within its share.
	maxJobsPerKey = 16
)

// keyCheckEvery is how often a running job looks whether its key was revoked (the revoke
// is made by another process, the CLI, so there is nothing to be told). A variable so a
// test can shorten it.
var keyCheckEvery = 10 * time.Second

// imageJobTTL is how long a finished job is kept for its client to fetch. A variable
// so a test can shorten it.
var imageJobTTL = 30 * time.Minute

type imageJob struct {
	id, keyID string
	created   int64
	started   time.Time
	done      bool
	finished  time.Time
	images    [][]byte
	usage     *usage // the turn's tokens and cost, when the runtime reported them; also for a failed job
	err       *apiError
	cancel    context.CancelFunc // ends the turn; nil until the runner attaches it
}

func (j *imageJob) bytes() (n int) {
	for _, b := range j.images {
		n += len(b)
	}
	return n
}

type imageJobs struct {
	now  func() time.Time
	mu   sync.Mutex
	jobs map[string]*imageJob
	// stuckAfter is how long a job may run before it is failed; zero means never.
	stuckAfter time.Duration
}

func newImageJobs(now func() time.Time) *imageJobs {
	return &imageJobs{now: now, jobs: map[string]*imageJob{}}
}

// wantsAsync reports whether the request asks to be answered with a job.
func wantsAsync(r *http.Request) bool {
	for _, v := range r.Header.Values("Prefer") {
		for _, tok := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(strings.SplitN(tok, ";", 2)[0]), "respond-async") {
				return true
			}
		}
	}
	return false
}

// add makes a running job for key, after dropping the finished jobs that are too old
// and, while the jobs are too many or hold too many bytes, the oldest finished ones. A
// running job past stuckAfter is failed first, so one that never ends does not keep
// its place. It reports false when every job kept is still running.
func (s *imageJobs) add(keyID string) (*imageJob, bool) {
	s.mu.Lock()
	now := s.now()
	s.purgeExpiredLocked(now, nil)
	s.trimKey(keyID) // before failStuck: a job failed just now is for its client to read
	cancels := s.failStuck(now)
	s.trim(nil, 1)
	if len(s.jobs) >= maxImageJobs {
		s.mu.Unlock()
		for _, c := range cancels {
			c()
		}
		return nil, false
	}
	j := &imageJob{id: newRequestID("imgjob_"), keyID: keyID, created: now.Unix(), started: now}
	s.jobs[j.id] = j
	s.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	return j, true
}

func (s *imageJobs) purgeExpiredLocked(now time.Time, keep *imageJob) {
	for id, j := range s.jobs {
		if j != keep && j.done && now.Sub(j.finished) > imageJobTTL {
			delete(s.jobs, id)
		}
	}
}

// trimKey drops the oldest finished jobs of key while it holds maxJobsPerKey or more, so
// that the new job fits inside its share. The caller holds the lock.
func (s *imageJobs) trimKey(keyID string) {
	for {
		held := 0
		var oldest *imageJob
		for _, j := range s.jobs {
			if j.keyID != keyID {
				continue
			}
			held++
			if j.done && (oldest == nil || j.finished.Before(oldest.finished)) {
				oldest = j
			}
		}
		if held < maxJobsPerKey || oldest == nil { // room, or all of them running
			return
		}
		delete(s.jobs, oldest.id)
	}
}

// failStuck ends the running jobs that have outlived stuckAfter and returns their cancel
// functions so the caller can stop their turns and watchers outside the lock.
func (s *imageJobs) failStuck(now time.Time) []context.CancelFunc {
	if s.stuckAfter <= 0 {
		return nil
	}
	var cancels []context.CancelFunc
	for _, j := range s.jobs {
		if !j.done && now.Sub(j.started) > s.stuckAfter {
			j.err = &apiError{Status: http.StatusBadGateway, Type: "api_error", Code: "runtime_error",
				Message: "The image job did not finish in time and was dropped."}
			j.done, j.finished = true, now
			if j.cancel != nil {
				cancels = append(cancels, j.cancel)
				j.cancel = nil
			}
		}
	}
	return cancels
}

// trim drops the oldest finished jobs (never keep) while there is no room for room more
// jobs or the images held are too many bytes. The caller holds the lock.
func (s *imageJobs) trim(keep *imageJob, room int) {
	held := 0
	perKey := map[string]int{}
	var finished []*imageJob
	for _, j := range s.jobs {
		held += j.bytes()
		perKey[j.keyID]++
		if j.done && j != keep {
			finished = append(finished, j)
		}
	}
	// The jobs of keys over their share go first, each group oldest first.
	slices.SortFunc(finished, func(a, b *imageJob) int {
		if oa, ob := perKey[a.keyID] > maxJobsPerKey, perKey[b.keyID] > maxJobsPerKey; oa != ob {
			if oa {
				return -1
			}
			return 1
		}
		return a.finished.Compare(b.finished)
	})
	for _, j := range finished {
		if len(s.jobs)+room <= maxImageJobs && held <= maxJobBytes {
			break
		}
		delete(s.jobs, j.id)
		held -= j.bytes()
	}
}

// finish records the end of a job, then drops expired and older finished jobs while too many
// bytes are held: the bound holds when images arrive, not only when the next job is added.
func (s *imageJobs) finish(j *imageJob, images [][]byte, e *apiError, u *usage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j.done { // dropped as stuck: the client has been told
		return
	}
	now := s.now()
	j.images, j.err, j.usage, j.done, j.finished = images, e, u, true, now
	j.cancel = nil
	s.purgeExpiredLocked(now, j)
	s.trim(j, 0)
}

// get returns the job of key with id, false when there is none, it is another key's, or it
// has expired past imageJobTTL.
func (s *imageJobs) get(keyID, id string) (snapshot imageJob, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	if j == nil || j.keyID != keyID {
		return imageJob{}, false
	}
	if j.done && s.now().Sub(j.finished) > imageJobTTL {
		delete(s.jobs, id)
		return imageJob{}, false
	}
	return *j, true
}

// attach gives j the function that ends its turn; if j was already marked done (e.g. dropped
// as stuck before attach ran), cancel is invoked immediately.
func (s *imageJobs) attach(j *imageJob, cancel context.CancelFunc) {
	s.mu.Lock()
	done := j.done
	if !done {
		j.cancel = cancel
	}
	s.mu.Unlock()
	if done && cancel != nil {
		cancel()
	}
}

// remove deletes the job of key with id, ending its turn when it still runs; it reports
// whether there was one and whether it was running.
func (s *imageJobs) remove(keyID, id string) (found, wasRunning bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	if j == nil || j.keyID != keyID {
		return false, false
	}
	delete(s.jobs, id)
	if !j.done && j.cancel != nil {
		j.cancel()
	}
	return true, !j.done
}

func writeJobAccepted(w http.ResponseWriter, j *imageJob) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Location", "/v1/images/jobs/"+j.id)
	w.Header().Set("Retry-After", "5")
	w.WriteHeader(http.StatusAccepted)
	fmt.Fprintf(w, `{"id":%q,"object":"image.job","status":"in_progress","created":%d}`+"\n", j.id, j.created)
}

// runImageJob is the turn of an accepted request, run on its own: the request has been
// answered, and the turn ends at the turn timeout or when the server stops.
//
// Its log line is the outcome: the request id of the accepting request appears twice, on
// the 202 line written when the job was accepted (ms is the accept only) and here, with
// the whole duration and the job's end state. Count requests from the lines whose detail
// starts "job accepted" and outcomes from those whose detail starts "job <id>".
func (g *Gateway) runImageJob(ctx context.Context, cancel context.CancelFunc, j *imageJob, pr Principal, begin time.Time, model, autoBy string, eff Policy, m ModelInfo, slot int, release func(), n int, size, prompt string) {
	defer cancel()
	go g.cancelWhenRevoked(ctx, cancel, pr)
	status, detail := http.StatusOK, ""
	defer func() { g.logRequest(pr, begin, model, status, "", autoBy, "job "+j.id+detail) }()
	// This goroutine has no net/http recover above it: a panic here would end the
	// process. Fail the job instead, and give the slot back (release is once-guarded).
	defer release()
	defer func() {
		if r := recover(); r != nil {
			status, detail = http.StatusInternalServerError, " panic"
			g.jobs.finish(j, nil, errInternal("The image job crashed."), nil)
		}
	}()
	res, imgs, note, e, gone := g.makeImages(ctx, m, eff, pr, slot, release, n, size, prompt)
	switch {
	case gone: // the server stopped
		status = 499
		e = g.cancelledError()
	case e != nil:
		status, detail = e.Status, " "+e.detail
	case note != "":
		detail = " " + note
	}
	g.jobs.finish(j, imgs, e, usageFrom(res))
}

// cancelWhenRevoked ends the turn of a job whose key has been revoked, so it stops
// spending the runtime's quota for a caller that is no longer allowed.
func (g *Gateway) cancelWhenRevoked(ctx context.Context, cancel context.CancelFunc, pr Principal) {
	t := time.NewTicker(keyCheckEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			k, err := g.deps.Keys.Get(ctx, pr.ProfileID, pr.KeyID)
			if errors.Is(err, apikeys.ErrNotFound) || (err == nil && k.RevokedAt != nil) {
				cancel()
				return
			}
		}
	}
}

// handleImageJobDelete is DELETE /v1/images/jobs/{id}: it ends the job's turn when it is
// still running and forgets the job. Only the key that made the job may.
func (g *Gateway) handleImageJobDelete() func(http.ResponseWriter, *http.Request, Principal) {
	return func(w http.ResponseWriter, r *http.Request, pr Principal) {
		id := r.PathValue("id")
		found, running := g.jobs.remove(pr.KeyID, id)
		if !found {
			writeError(w, &apiError{Status: http.StatusNotFound, Type: "invalid_request_error", Code: "job_not_found", Param: "id",
				Message: "No such image job for this key."})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, `{"id":%q,"object":"image.job","deleted":true,"cancelled":%t}`+"\n", id, running)
	}
}

// handleImageJob is GET /v1/images/jobs/{id}.
func (g *Gateway) handleImageJob() func(http.ResponseWriter, *http.Request, Principal) {
	return func(w http.ResponseWriter, r *http.Request, pr Principal) {
		j, ok := g.jobs.get(pr.KeyID, r.PathValue("id"))
		if !ok {
			writeError(w, &apiError{Status: http.StatusNotFound, Type: "invalid_request_error", Code: "job_not_found", Param: "id",
				Message: "No such image job for this key. A finished job is kept for " + imageJobTTL.String() + "."})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		head := fmt.Sprintf(`"id":%q,"object":"image.job",`, j.id)
		switch {
		case !j.done:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "5")
			fmt.Fprintf(w, `{%s"status":"in_progress","created":%d}`+"\n", head, j.created)
		case j.err != nil:
			w.Header().Set("Content-Type", "application/json")
			var env struct {
				Error json.RawMessage `json:"error"`
			}
			_ = json.Unmarshal(j.err.body(), &env)
			tail := ""
			if j.usage != nil {
				b, _ := json.Marshal(j.usage)
				tail = `,"usage":` + string(b)
			}
			fmt.Fprintf(w, `{%s"status":"failed","created":%d,"http_status":%d,"error":%s%s}`+"\n", head, j.created, j.err.Status, env.Error, tail)
		default:
			writeImagesWith(w, head+`"status":"completed",`, j.created, j.images, j.usage)
		}
	}
}
