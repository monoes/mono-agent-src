// True while setup is open over the running app (OnboardingGate marks the
// mounted app's host with data-under-onboarding). The app's key listeners on
// window or document in the capture phase run before setup's own and see
// setup's keys too; they return early while this is true, so Escape (or Tab)
// meant for setup never closes or traps an app overlay.
export function underOnboarding() {
  return typeof document !== 'undefined' && !!document.querySelector('[data-under-onboarding]')
}
