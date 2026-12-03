// Package gormcontract_test 校验 errorx 的文本匹配与真实 GORM 内置错误文案的兼容性。
//
// errorx 模块本身不依赖 GORM；GORM 仅作为本独立模块的测试依赖存在，
// 这样既能让 errorx 的使用者不必把 GORM 编译进二进制，又能在 GORM 升级时
// 第一时间发现文案契约漂移。若本测试失败，请同步 errorx 的 matchGormErrorText。
package gormcontract_test

import (
	"fmt"
	"testing"

	"github.com/keron-8620/go-pkg/errorx"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestGormErrorTextContract(t *testing.T) {
	reg := errorx.NewRegistry(errorx.Options{})
	cases := []struct {
		err  error
		code errorx.BizCode
	}{
		{gorm.ErrRecordNotFound, errorx.CodeResourceNotFound},
		{gorm.ErrDuplicatedKey, errorx.CodeDuplicatedKey},
		{gorm.ErrForeignKeyViolated, errorx.CodeForeignKeyViolated},
		{gorm.ErrCheckConstraintViolated, errorx.CodeCheckConstraintViolated},
		{gorm.ErrMissingWhereClause, errorx.CodeMissingWhereClause},
		{gorm.ErrPrimaryKeyRequired, errorx.CodePrimaryKeyRequired},
		{gorm.ErrModelValueRequired, errorx.CodeModelValueRequired},
		{gorm.ErrModelAccessibleFieldsRequired, errorx.CodeModelAccessibleFieldsRequired},
		{gorm.ErrSubQueryRequired, errorx.CodeSubQueryRequired},
		{gorm.ErrUnsupportedDriver, errorx.CodeUnsupportedDriver},
		{schema.ErrUnsupportedDataType, errorx.CodeUnsupportedDriver},
		{gorm.ErrInvalidData, errorx.CodeInvalidData},
		{gorm.ErrInvalidField, errorx.CodeInvalidField},
		{gorm.ErrEmptySlice, errorx.CodeEmptySlice},
		{gorm.ErrInvalidValue, errorx.CodeInvalidValue},
		{gorm.ErrInvalidValueOfLength, errorx.CodeInvalidValueOfLength},
		{gorm.ErrPreloadNotAllowed, errorx.CodePreloadNotAllowed},
		{gorm.ErrInvalidTransaction, errorx.CodeInvalidTransaction},
		{gorm.ErrNotImplemented, errorx.CodeNotImplemented},
		{gorm.ErrUnsupportedRelation, errorx.CodeUnsupportedRelation},
		{gorm.ErrRegistered, errorx.CodeRegistered},
		{gorm.ErrDryRunModeUnsupported, errorx.CodeDryRunModeUnsupported},
		{gorm.ErrInvalidDB, errorx.CodeInvalidDB},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			mapped := reg.FromDBError(tc.err)
			if mapped.Code() != tc.code {
				t.Fatalf("reg.FromDBError(%q) = %d, want %d; GORM 文案变化时请同步 errorx.matchGormErrorText",
					tc.err.Error(), mapped.Code(), tc.code)
			}
			if tc.code == errorx.CodeResourceNotFound && !errorx.IsRecordNotFound(tc.err) {
				t.Fatalf("errorx.IsRecordNotFound(%q) = false", tc.err.Error())
			}
		})
	}
}

// TestGormErrorTextContract_WrappedPrefix 校验泛化词在带上下文前缀时仍能命中
// （errorx 对泛化词采用整串相等或 ": 关键词" 后缀匹配）。
func TestGormErrorTextContract_WrappedPrefix(t *testing.T) {
	reg := errorx.NewRegistry(errorx.Options{})
	cases := []struct {
		err  error
		code errorx.BizCode
	}{
		{fmt.Errorf("repo: %w", gorm.ErrNotImplemented), errorx.CodeNotImplemented},
		{fmt.Errorf("db: %w", gorm.ErrInvalidTransaction), errorx.CodeInvalidTransaction},
		{fmt.Errorf("schema: %w", gorm.ErrInvalidDB), errorx.CodeInvalidDB},
		{fmt.Errorf("store: %w", gorm.ErrRegistered), errorx.CodeRegistered},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			mapped := reg.FromDBError(tc.err)
			if mapped.Code() != tc.code {
				t.Fatalf("reg.FromDBError(%q) = %d, want %d", tc.err.Error(), mapped.Code(), tc.code)
			}
		})
	}
}
