package extension

// RedactURL is an address as a model may read it: scheme, host and path, the
// query without the values that may be secrets, a plain anchor as the only
// fragment, no user-info; "" for anything that is not http(s) or file.
func RedactURL(raw string) string { return redactURL(raw) }
