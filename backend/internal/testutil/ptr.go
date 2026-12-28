package testutil

// Ptr returns a pointer to v, for a literal in a fixture's nullable field.
func Ptr[T any](v T) *T { return &v }
