package db

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/keron-8620/go-pkg/errorx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFromDBError_CustomMappers 验证自定义 mapper 的生效顺序与回退规则。
func TestFromDBError_CustomMappers(t *testing.T) {
	reg := NewRegistry(errorx.Options{},
		nil, // nil mapper 应被安全跳过
		func(err error) (errorx.BizCode, bool) {
			var ora oraError
			if errors.As(err, &ora) {
				return errorx.CodeDuplicatedKey, true
			}
			return 0, false
		},
	)

	// mapper 命中：应优先于内置驱动文本匹配。
	e := reg.FromDBError(fmt.Errorf("insert: %w", oraError{msg: "ORA-00001: unique constraint violated"}))
	require.NotNil(t, e)
	assert.Equal(t, errorx.CodeDuplicatedKey, e.Code())

	// mapper 未命中：回退内置 database/sql 规则。
	e = reg.FromDBError(sql.ErrNoRows)
	require.NotNil(t, e)
	assert.Equal(t, errorx.CodeResourceNotFound, e.Code())

	// mapper 返回 0,true 视为未命中，继续回退。
	zero := NewRegistry(errorx.Options{}, func(error) (errorx.BizCode, bool) { return 0, true })
	assert.Equal(t, errorx.CodeDBError, zero.FromDBError(errors.New("unknown db failure")).Code())

	// mapper 优先于 BizCoder/ErrorCoder。
	precedence := NewRegistry(errorx.Options{}, func(error) (errorx.BizCode, bool) { return errorx.CodeDuplicatedKey, true })
	assert.Equal(t, errorx.CodeDuplicatedKey, precedence.FromDBError(dbCoderError{}).Code())
}

// TestRegistry_IsDBErrorCode 验证 Registry 作用域判断会使用自定义 mapper，
// 而包级 Is* 辅助函数仍只走内置规则。
func TestRegistry_IsDBErrorCode(t *testing.T) {
	reg := NewRegistry(errorx.Options{}, func(err error) (errorx.BizCode, bool) {
		var ora oraError
		if errors.As(err, &ora) {
			return errorx.CodeDuplicatedKey, true
		}
		return 0, false
	})

	assert.False(t, reg.IsDBErrorCode(nil, errorx.CodeDuplicatedKey))

	// 内置规则（database/sql）。
	assert.True(t, reg.IsDBErrorCode(sql.ErrNoRows, errorx.CodeResourceNotFound))
	assert.False(t, reg.IsDBErrorCode(sql.ErrNoRows, errorx.CodeDuplicatedKey))

	// 已有 *errorx.Error 与 BizCoder 错误。
	assert.True(t, reg.IsDBErrorCode(testRegistry.New(errorx.CodeInvalidParam, ""), errorx.CodeInvalidParam))
	assert.True(t, reg.IsDBErrorCode(dbCoderError{}, errorx.CodeDBError))

	// 自定义 mapper 命中；包级 Is* 不感知该 mapper。
	ora := oraError{msg: "ORA-00001: unique constraint violated"}
	assert.True(t, reg.IsDBErrorCode(ora, errorx.CodeDuplicatedKey))
	assert.False(t, IsDuplicatedKey(ora))

	// 已有 *errorx.Error 不被 mapper 改写：与 FromDBError 原样返回语义保持一致。
	allMatch := NewRegistry(errorx.Options{}, func(error) (errorx.BizCode, bool) { return errorx.CodeDuplicatedKey, true })
	assert.True(t, allMatch.IsDBErrorCode(allMatch.New(errorx.CodeInvalidParam, ""), errorx.CodeInvalidParam))
	assert.False(t, allMatch.IsDBErrorCode(allMatch.New(errorx.CodeInvalidParam, ""), errorx.CodeDuplicatedKey))
}

// TestNewRegistry_DBErrorMappersCopied 验证传入的 mapper 切片会被复制。
func TestNewRegistry_DBErrorMappersCopied(t *testing.T) {
	mappers := []DBErrorMapper{func(error) (errorx.BizCode, bool) { return errorx.CodeDuplicatedKey, true }}
	reg := NewRegistry(errorx.Options{}, mappers...)
	mappers[0] = func(error) (errorx.BizCode, bool) { return errorx.CodeResourceNotFound, true }
	assert.Equal(t, errorx.CodeDuplicatedKey, reg.FromDBError(oraError{msg: "x"}).Code())
}

type oraError struct{ msg string }

func (e oraError) Error() string { return e.msg }

type dbCoderError struct{}

func (dbCoderError) Error() string           { return "db coder" }
func (dbCoderError) BizCode() errorx.BizCode { return errorx.CodeDBError }
