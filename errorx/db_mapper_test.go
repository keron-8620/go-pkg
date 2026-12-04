package errorx

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFromDBError_CustomMappers 验证 Options.DBErrorMappers 的生效顺序与回退规则。
func TestFromDBError_CustomMappers(t *testing.T) {
	reg := NewRegistry(Options{
		DBErrorMappers: []DBErrorMapper{
			nil, // nil mapper 应被安全跳过
			func(err error) (BizCode, bool) {
				var ora oraError
				if errors.As(err, &ora) {
					return CodeDuplicatedKey, true
				}
				return 0, false
			},
		},
	})

	// mapper 命中：应优先于内置驱动文本匹配。
	e := reg.FromDBError(fmt.Errorf("insert: %w", oraError{msg: "ORA-00001: unique constraint violated"}))
	require.NotNil(t, e)
	assert.Equal(t, CodeDuplicatedKey, e.Code())

	// mapper 未命中：回退内置 database/sql 规则。
	e = reg.FromDBError(sql.ErrNoRows)
	require.NotNil(t, e)
	assert.Equal(t, CodeResourceNotFound, e.Code())

	// mapper 返回 0,true 视为未命中，继续回退。
	zero := NewRegistry(Options{DBErrorMappers: []DBErrorMapper{
		func(error) (BizCode, bool) { return 0, true },
	}})
	assert.Equal(t, CodeDBError, zero.FromDBError(errors.New("unknown db failure")).Code())

	// mapper 优先于 BizCoder/ErrorCoder。
	precedence := NewRegistry(Options{DBErrorMappers: []DBErrorMapper{
		func(error) (BizCode, bool) { return CodeDuplicatedKey, true },
	}})
	assert.Equal(t, CodeDuplicatedKey, precedence.FromDBError(dbCoderError{}).Code())
}

// TestRegistry_IsDBErrorCode 验证 Registry 作用域判断会使用自定义 mapper，
// 而包级 Is* 辅助函数仍只走内置规则。
func TestRegistry_IsDBErrorCode(t *testing.T) {
	reg := NewRegistry(Options{DBErrorMappers: []DBErrorMapper{
		func(err error) (BizCode, bool) {
			var ora oraError
			if errors.As(err, &ora) {
				return CodeDuplicatedKey, true
			}
			return 0, false
		},
	}})

	assert.False(t, reg.IsDBErrorCode(nil, CodeDuplicatedKey))

	// 内置规则（database/sql）。
	assert.True(t, reg.IsDBErrorCode(sql.ErrNoRows, CodeResourceNotFound))
	assert.False(t, reg.IsDBErrorCode(sql.ErrNoRows, CodeDuplicatedKey))

	// 已有 *Error 与 BizCoder 错误。
	assert.True(t, reg.IsDBErrorCode(testRegistry.New(CodeInvalidParam, ""), CodeInvalidParam))
	assert.True(t, reg.IsDBErrorCode(dbCoderError{}, CodeDBError))

	// 自定义 mapper 命中；包级 Is* 不感知该 mapper。
	ora := oraError{msg: "ORA-00001: unique constraint violated"}
	assert.True(t, reg.IsDBErrorCode(ora, CodeDuplicatedKey))
	assert.False(t, IsDuplicatedKey(ora))

	// 已有 *Error 不被 mapper 改写：与 FromDBError 原样返回语义保持一致。
	allMatch := NewRegistry(Options{DBErrorMappers: []DBErrorMapper{
		func(error) (BizCode, bool) { return CodeDuplicatedKey, true },
	}})
	assert.True(t, allMatch.IsDBErrorCode(allMatch.New(CodeInvalidParam, ""), CodeInvalidParam))
	assert.False(t, allMatch.IsDBErrorCode(allMatch.New(CodeInvalidParam, ""), CodeDuplicatedKey))
}

// TestNewRegistry_DBErrorMappersCopied 验证 Options 中的 mapper 切片会被复制。
func TestNewRegistry_DBErrorMappersCopied(t *testing.T) {
	mappers := []DBErrorMapper{func(error) (BizCode, bool) { return CodeDuplicatedKey, true }}
	reg := NewRegistry(Options{DBErrorMappers: mappers})
	mappers[0] = func(error) (BizCode, bool) { return CodeResourceNotFound, true }
	assert.Equal(t, CodeDuplicatedKey, reg.FromDBError(oraError{msg: "x"}).Code())
}

type oraError struct{ msg string }

func (e oraError) Error() string { return e.msg }

type dbCoderError struct{}

func (dbCoderError) Error() string    { return "db coder" }
func (dbCoderError) BizCode() BizCode { return CodeDBError }
