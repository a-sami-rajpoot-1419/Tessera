package store

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// Errors from the index API. The SQLSTATE codes are raised in migrations/0003_api.sql.
var (
	// ErrConflict: the key is already recorded with different data. One of the two chain
	// reads is wrong; the caller must not overwrite or skip it silently.
	ErrConflict = errors.New("conflicting record")
	// ErrInvalidTransition: a header resolution that its current state does not allow.
	ErrInvalidTransition = errors.New("invalid state transition")
	// ErrCursorRegression: a cursor would move backwards.
	ErrCursorRegression = errors.New("cursor regression")
	// ErrInvalidArgument: a value that breaks a column's type or check.
	ErrInvalidArgument = errors.New("invalid argument")
	// ErrSchemaBehind: the database schema is older than this binary needs.
	ErrSchemaBehind = errors.New("database schema is behind")
)

// SQLSTATEs the API raises, plus the integrity violations Postgres raises for a value
// that breaks a domain or check.
var sqlstateErrors = map[string]error{
	"TS001": ErrConflict,
	"TS002": ErrInvalidTransition,
	"TS003": ErrCursorRegression,
	"TS004": ErrInvalidArgument,
	"23505": ErrConflict,        // unique_violation: e.g. a second ID for one (chain, app, nonce)
	"23502": ErrInvalidArgument, // not_null_violation
	"23514": ErrInvalidArgument, // check_violation (domains and table checks)
	"22003": ErrInvalidArgument, // numeric_value_out_of_range
	"22P02": ErrInvalidArgument, // invalid_text_representation
}

// mapErr classifies a database error. The server's message names the offending key or
// constraint and never contains connection details.
func mapErr(op string, err error) error {
	if err == nil {
		return nil
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		if sentinel, ok := sqlstateErrors[pe.Code]; ok {
			detail := pe.Message
			if pe.ConstraintName != "" {
				detail += " (" + pe.ConstraintName + ")"
			}
			return fmt.Errorf("%s: %w: %s", op, sentinel, detail)
		}
	}
	return fmt.Errorf("%s: %w", op, err)
}
