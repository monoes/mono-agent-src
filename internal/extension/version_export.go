package extension

// OlderThan reports whether an extension of this version is older than floor;
// an unreadable or blank version is.
func OlderThan(version, floor string) bool { return olderThan(version, floor) }
