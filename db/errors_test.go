package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/keron-8620/go-pkg/db"
	"github.com/keron-8620/go-pkg/errorx"
)

type typedNilError struct{}

func (*typedNilError) Error() string { return "typed nil" }

func TestMapError(t *testing.T) {
	t.Parallel()

	existing := errorx.NewRegistry(errorx.Options{}).New(errorx.CodeInvalidField, "invalid field")
	wrapped := fmt.Errorf("query users: %w", existing)
	var typedNil *typedNilError

	tests := []struct {
		name     string
		in       error
		wantNil  bool
		wantCode errorx.BizCode
		wantIs   []error
		wantSame error
	}{
		{name: "nil", in: nil, wantNil: true},
		{name: "typed nil", in: typedNil, wantNil: true},
		{
			name:     "sql no rows",
			in:       sql.ErrNoRows,
			wantCode: errorx.CodeResourceNotFound,
			wantIs:   []error{db.ErrRecordNotFound, sql.ErrNoRows},
		},
		{
			name:     "record not found text",
			in:       errors.New("record not found"),
			wantCode: errorx.CodeResourceNotFound,
			wantIs:   []error{db.ErrRecordNotFound},
		},
		{
			name:     "mysql duplicate entry",
			in:       errors.New("Error 1062: Duplicate entry 'admin' for key 'users.idx_username'"),
			wantCode: errorx.CodeDuplicatedKey,
			wantIs:   []error{db.ErrDuplicatedKey},
		},
		{
			name:     "foreign key constraint",
			in:       errors.New("violates foreign key constraint 'fk_users_role'"),
			wantCode: errorx.CodeForeignKeyViolated,
			wantIs:   []error{db.ErrForeignKeyViolated},
		},
		{
			name:     "check constraint",
			in:       errors.New("error 3819: check constraint 'chk_age' is violated"),
			wantCode: errorx.CodeCheckConstraintViolated,
			wantIs:   []error{db.ErrCheckConstraintViolated},
		},
		{
			name:     "context canceled",
			in:       context.Canceled,
			wantCode: errorx.CodeCanceled,
			wantIs:   []error{context.Canceled},
		},
		{
			name:     "context deadline exceeded",
			in:       context.DeadlineExceeded,
			wantCode: errorx.CodeDeadlineExceeded,
			wantIs:   []error{context.DeadlineExceeded},
		},
		{
			name:     "unknown error",
			in:       errors.New("connection reset by peer"),
			wantCode: errorx.CodeDBError,
			wantIs:   []error{db.ErrDatabase},
		},
		{
			name:     "existing errorx error is returned as is",
			in:       existing,
			wantCode: errorx.CodeInvalidField,
			wantSame: existing,
		},
		{
			name:     "wrapped errorx error keeps its wrapper",
			in:       wrapped,
			wantCode: errorx.CodeInvalidField,
			wantSame: wrapped,
			wantIs:   []error{existing, db.ErrInvalidField},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := db.MapError(tt.in)
			if tt.wantNil {
				if got != nil {
					t.Fatalf("MapError() = %v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("MapError() = nil, want error")
			}
			if tt.wantSame != nil && got != tt.wantSame {
				t.Fatalf("MapError() = %p, want same instance %p", got, tt.wantSame)
			}

			e, ok := errorx.FromError(got)
			if !ok {
				t.Fatalf("MapError() = %T, want *errorx.Error in chain", got)
			}
			if e.Code() != tt.wantCode {
				t.Fatalf("MapError() code = %d, want %d", e.Code(), tt.wantCode)
			}
			for _, target := range tt.wantIs {
				if !errors.Is(got, target) {
					t.Errorf("errors.Is(%v, %v) = false, want true", got, target)
				}
			}
		})
	}
}

func TestIsHelpers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		err   error
		check func(error) bool
		want  bool
	}{
		{"raw sql no rows", sql.ErrNoRows, db.IsRecordNotFound, true},
		{"record not found text", errors.New("record not found"), db.IsRecordNotFound, true},
		{"unrelated error", errors.New("connection failed"), db.IsRecordNotFound, false},
		{"nil", nil, db.IsRecordNotFound, false},
		{"duplicate entry", errors.New("Error 1062: Duplicate entry 'admin' for key 'PRIMARY'"), db.IsDuplicatedKey, true},
		{"foreign key", errors.New("violates foreign key constraint 'fk_users_role'"), db.IsForeignKeyViolated, true},
		{"check constraint", errors.New("violates check constraint"), db.IsCheckConstraintViolated, true},
		{"missing where", errors.New("WHERE conditions required"), db.IsMissingWhereClause, true},
		{"invalid transaction", errors.New("invalid transaction"), db.IsInvalidTransaction, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.check(tt.err); got != tt.want {
				t.Fatalf("check(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}

	mapped := db.MapError(sql.ErrNoRows)
	if !db.IsRecordNotFound(mapped) {
		t.Error("IsRecordNotFound(mapped sql.ErrNoRows) = false, want true")
	}
	if !db.IsRecordNotFound(fmt.Errorf("load user: %w", mapped)) {
		t.Error("IsRecordNotFound(wrapped mapped error) = false, want true")
	}
}
