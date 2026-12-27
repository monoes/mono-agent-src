package dbnodes

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// WithMockSQLForTest exposes withMockSQL to external test packages (dbnodes_test).
func WithMockSQLForTest(t *testing.T) sqlmock.Sqlmock {
	return withMockSQL(t)
}
