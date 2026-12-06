package chat

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/monoes/mono-agent/internal/a2ui"
	"github.com/monoes/mono-agent/internal/a2ui/surfaces"
	"github.com/monoes/mono-agent/internal/ai/chatevents"
	"github.com/monoes/mono-agent/internal/dynorg"
	"github.com/monoes/mono-agent/internal/tasks"
)

// missionCard is what brings one mission plan card up to date.
type missionCard struct {
	surface string
	ref     chatevents.UIRef
	msgs    [][]byte
}

// missionCards are the changes that bring the chat's live mission plan cards
// up to date with their missions (dynorg.MissionCardRefresh): progress, and
// the running card once the plan was approved. A card whose mission cannot be
// read is left as it is.
func (e *sysEnv) missionCards(ctx context.Context, evs []chatevents.Event, replay *dynorg.UIReplay, profileID string) []missionCard {
	var ids []string
	for id := range replay.Authors {
		if strings.HasPrefix(id, "mission-") && !strings.HasPrefix(id, "mission-report-") {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	sort.Strings(ids)
	db, err := e.cfg.OpenDB()
	if err != nil {
		return nil
	}
	defer db.Close()
	store := tasks.NewStore(db.DB)
	var out []missionCard
	for _, id := range ids {
		card := replay.Registry.Surface(id)
		ref := refOfSurface(evs, id)
		sid, err := strconv.ParseInt(ref.ID, 10, 64)
		// Only a plan or running card: a notice that took its place has no bars.
		if card == nil || card.Prov != a2ui.FromSystem || ref.Kind != surfaces.RefMissionPlan || err != nil ||
			surfaces.MissionSurfaceID(sid) != id || card.Components["prog"] == nil {
			continue
		}
		msgs, err := dynorg.MissionCardRefresh(ctx, store, profileID, tasks.Actor{Kind: tasks.Human}, sid, card)
		if err == nil && len(msgs) > 0 {
			out = append(out, missionCard{surface: id, ref: ref, msgs: msgs})
		}
	}
	return out
}
