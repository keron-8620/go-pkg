package errorx

import (
	"errors"
	"testing"
)

func BenchmarkNew_ClientCode(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = testRegistry.New(CodeInvalidParam, "")
	}
}

func BenchmarkNew_ServerCode(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = testRegistry.New(CodeSystemError, "")
	}
}

func BenchmarkFromDBError(b *testing.B) {
	cause := errors.New("record not found")
	b.ReportAllocs()
	for b.Loop() {
		_ = testRegistry.FromDBError(cause)
	}
}

func BenchmarkIsCode(b *testing.B) {
	err := testRegistry.New(CodeInvalidParam, "")
	b.ReportAllocs()
	for b.Loop() {
		if !IsCode(err, CodeInvalidParam) {
			b.Fatal("IsCode returned false")
		}
	}
}

func BenchmarkWrap_ServerCode(b *testing.B) {
	cause := errors.New("invalid db")
	b.ReportAllocs()
	for b.Loop() {
		_ = testRegistry.Wrap(cause, CodeSystemError, "")
	}
}

func BenchmarkErrorLogValue(b *testing.B) {
	err := testRegistry.New(CodeInvalidParam, "bad").
		WithDetails(map[string]any{"k": "v"}, []int{1, 2, 3}).
		WithField("user_id", 42)
	b.ReportAllocs()
	for b.Loop() {
		_ = err.LogValue()
	}
}

func BenchmarkIsCode_Miss(b *testing.B) {
	err := testRegistry.New(CodeInvalidParam, "")
	b.ReportAllocs()
	for b.Loop() {
		_ = IsCode(err, CodeForbidden)
	}
}
