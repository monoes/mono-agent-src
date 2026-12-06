// The work a setup step started that goes on when setup closes: the binding
// call keeps running in Go after the step is gone (browser pairing and the
// background service start, an agent install), and so does turning monomind
// on (its own store, monomindInit.js). OnboardingGate asks stepWorkRunning()
// when the person closes setup over the app, and says that it goes on.
import { getMonomindInit } from './monomindInit.js'

let running = 0

/** Counts the work while promise is pending; resolves to its answer. */
export async function trackStepWork(promise) {
  running += 1
  try {
    return await promise
  } finally {
    running -= 1
  }
}

/** True while a step's work started with trackStepWork, or monomind's init, still runs. */
export function stepWorkRunning() {
  return running > 0 || getMonomindInit().status === 'running'
}
