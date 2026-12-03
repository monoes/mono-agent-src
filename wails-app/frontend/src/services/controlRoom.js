// The control room bindings (wails-app/app_doomsday.go). Each call resolves to the CLI's JSON (`doomsday overview`,
// `doomsday feed`, `doomsday stop`, `doomsday rubric`) or to {error} and never rejects. There is no start, run approve,
// pause or resume here: those are the terminal's. stop takes no argument. A finish's rubric is answered here (#1835): the
// binding asks the person in a native dialog first.
import * as GoApp from '../wailsjs/go/main/App'

const run = (call) => Promise.resolve()
  .then(call)
  .then(r => (typeof r === 'string' ? JSON.parse(r) : r))
  .catch(e => ({ error: e?.message || String(e) }))

// Said after a start or a Stop: the nav asks again now instead of at its next poll.
export const CONTROL_ROOM_CHANGED = 'monoagent:controlroom-changed'

export const controlRoomApi = {
  // {mode_available, run_exists}; both false on any failure.
  probe:    () => run(() => GoApp.DoomsdayProbe()),
  overview: () => run(() => GoApp.DoomsdayOverview()),
  // The run's state and where the boss's first turn stands: {active, first_turn, first_turn_error}.
  status:   () => run(() => GoApp.DoomsdayStatus()),
  // before 0 = newest page; limit 0 = the CLI's default.
  feed:     (before = 0, limit = 0) => run(() => GoApp.DoomsdayFeed(before, limit)),
  // The rubrics of the finish that wait for the person: [{id, statement, dossier, hash}] (null: none).
  rubrics:  () => run(() => GoApp.DoomsdayRubrics()),
  // One answer on a rubric, bound to the dossier hash the person was shown; {ok, output} or {error, code}.
  decideRubric: (id, approve, hash, note = '') => run(() => GoApp.DoomsdayRubricDecide(id, approve, hash, note)),
  // {ok, stopped, output, detail, code}
  stop:     () => run(() => GoApp.DoomsdayStop()).then(r => { window.dispatchEvent(new Event(CONTROL_ROOM_CHANGED)); return r }),
}
