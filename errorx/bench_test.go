package errorx

import (
	"testing"

	"gorm.io/gorm"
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
	b.ReportAllocs()
	for b.Loop() {
		_ = FromDBError(gorm.ErrRecordNotFound)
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
