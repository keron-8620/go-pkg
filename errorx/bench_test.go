package errorx

import (
	"errors"
	"testing"
)

func BenchmarkNew_ClientCode(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = CodeInvalidParam.Error()
	}
}

func BenchmarkNew_ServerCode(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = CodeSystemError.Error()
	}
}

func BenchmarkFromDBError(b *testing.B) {
	cause := errors.New("record not found")
	b.ReportAllocs()
	for b.Loop() {
		_ = FromDBError(cause)
	}
}

func BenchmarkIsCode(b *testing.B) {
	err := CodeInvalidParam.Error()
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
		_ = Wrap(cause, CodeSystemError, "")
	}
}

func BenchmarkIsCode_Miss(b *testing.B) {
	err := CodeInvalidParam.Error()
	b.ReportAllocs()
	for b.Loop() {
		_ = IsCode(err, CodeForbidden)
	}
}
