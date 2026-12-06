// The words of the cards MonoAgent builds itself (internal/a2ui/surfaces and
// the notes `chat ui action` and `chat ui sync-hil` write) are journaled in
// English: the app and the browser side panel read the same journal, each in
// its own language. hostText translates them as a card is drawn: only on a
// host (system) card, only a literal text (never one bound to the card's
// data, such as a mission report), a whole text or a known start of one.
// Anything it does not know is shown as written. An agent's card is never
// translated. hostText.test.js keeps these tables in step with the Go card
// builders' golden cards.

// Whole texts, as the host writes them, and their key under a2uiHost.
export const HOST_TEXTS = {
  Approve: 'approve',
  Reject: 'reject',
  Continue: 'continue',
  Stop: 'stop',
  'Edit plan': 'editPlan',
  'Close mission': 'closeMission',
  Running: 'running',
  'Approval needed': 'approvalNeeded',
  'Mission plan': 'missionPlan',
  'Mission report': 'missionReport',
  'Your answer': 'yourAnswer',
  Message: 'message',
  Subject: 'subject',
  'Tasks done': 'tasksDone',
  'Estimated of budget (USD)': 'estimatedOfBudget',
  'Spent of budget (USD)': 'spentOfBudget',
  'To approve and start this plan in the Tasks tab, open this mission there.': 'approveInTasks',
  Answered: 'answered',
  Sent: 'sent',
  'Approved by you': 'approvedByYou',
  'Rejected by you': 'rejectedByYou',
  'Approved, being sent now': 'approvedBeingSent',
  'Approved by you. Sending now: this can take a while': 'sendingNow',
  'Mission stopped by you': 'missionStopped',
  'Mission closed by you': 'missionClosed',
  'No longer pending': 'noLongerPending',
  'Not sent: this send was rejected': 'notSentRejected',
  'Not rejected: it was already sent': 'notRejectedSent',
  'Not rejected: it was already approved and is being sent': 'notRejectedBeingSent',
  'The item is still waiting: nothing was decided': 'stillWaiting',
  'The outcome of this send is not known: check Communications': 'outcomeNotKnown',
  'The outcome of this send is unknown: check Communications and the destination. It is not sent again': 'outcomeUnknown',
  'This item cannot be approved from a chat: decide it in Communications': 'approvalsPage',
  'This item changed and cannot be shown whole here: decide it in Communications': 'unshowable',
}

// Known starts of a host text, and their key: what follows (a name, an
// error) is shown as written.
export const HOST_PREFIXES = {
  'To: ': 'to',
  'Profile: ': 'profile',
  'Via: ': 'via',
  'Through: ': 'through',
  'Prepared by: ': 'preparedBy',
  'Workflow: ': 'workflow',
  'Subject: ': 'subjectIs',
  'Fetched from: ': 'fetchedFrom',
  'Cannot be approved here: ': 'cannotApprove',
  'Approved by you, but sending failed: ': 'sendFailed',
  'Not rejected: it was approved and sending failed: ': 'notRejectedFailed',
  'Already approved, and sending failed: ': 'alreadyFailed',
}

// Host texts with numbers in them, and the names the numbers take in the key.
export const HOST_PATTERNS = [
  { re: /^Plan, round (\d+)$/, key: 'planRound', args: ['n'] },
  { re: /^(\d+) tasks$/, key: 'taskCount', args: ['n'] },
  { re: /^Estimated cost: \$([\d.]+) \(no budget set\)$/, key: 'estimatedCost', args: ['usd'] },
  { re: /^Spent: \$([\d.]+) \(no budget set\)$/, key: 'spentNoBudget', args: ['usd'] },
  { re: /^(\d+) tasks · (\d+) done · (\d+) verified · (\d+) unfinished · (\d+) artifacts$/, key: 'reportCounts', args: ['tasks', 'done', 'verified', 'unfinished', 'artifacts'] },
]

// hostText is s in the reader's language when it is a host word: system says
// the card is the host's, prefixes that a known start may be translated (not
// on a question card, whose questions are a worker's own words).
export function hostText(s, system, prefixes, t) {
  if (!system || typeof s !== 'string' || !s) return s
  if (Object.hasOwn(HOST_TEXTS, s)) return t(`a2uiHost.${HOST_TEXTS[s]}`, { defaultValue: s })
  if (!prefixes) return s
  for (const p of HOST_PATTERNS) {
    const m = s.match(p.re)
    if (m) return t(`a2uiHost.${p.key}`, { ...Object.fromEntries(p.args.map((a, i) => [a, m[i + 1]])), defaultValue: s })
  }
  for (const [start, key] of Object.entries(HOST_PREFIXES)) {
    if (s.startsWith(start)) return `${t(`a2uiHost.${key}`, { defaultValue: start.trim() })} ${s.slice(start.length)}`
  }
  return s
}
