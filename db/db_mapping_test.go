package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/keron-8620/go-pkg/errorx"
	"github.com/stretchr/testify/assert"
)

// 以下测试 sentinel 的文案与常见 ORM 内置错误保持一致；db 包不依赖任何 ORM。
var testRegistry = NewRegistry(errorx.Options{})

var (
	errDBRecordNotFound                = errors.New("record not found")
	errDBDuplicatedKey                 = errors.New("duplicated key not allowed")
	errDBForeignKeyViolated            = errors.New("violates foreign key constraint")
	errDBCheckConstraintViolated       = errors.New("violates check constraint")
	errDBMissingWhereClause            = errors.New("WHERE conditions required")
	errDBPrimaryKeyRequired            = errors.New("primary key required")
	errDBModelValueRequired            = errors.New("model value required")
	errDBModelAccessibleFieldsRequired = errors.New("model accessible fields required")
	errDBSubQueryRequired              = errors.New("sub query required")
	errDBUnsupportedDriver             = errors.New("unsupported driver")
	errDBUnsupportedDataType           = errors.New("unsupported data type")
	errDBInvalidData                   = errors.New("unsupported data")
	errDBInvalidField                  = errors.New("invalid field")
	errDBEmptySlice                    = errors.New("empty slice found")
	errDBInvalidValue                  = errors.New("invalid value, should be pointer to struct or slice")
	errDBInvalidValueOfLength          = errors.New("invalid association values, length doesn't match")
	errDBPreloadNotAllowed             = errors.New("preload is not allowed when count is used")
	errDBInvalidTransaction            = errors.New("invalid transaction")
	errDBNotImplemented                = errors.New("not implemented")
	errDBUnsupportedRelation           = errors.New("unsupported relations")
	errDBRegistered                    = errors.New("registered")
	errDBDryRunModeUnsupported         = errors.New("dry run mode unsupported")
	errDBInvalidDB                     = errors.New("invalid db")
)

func TestFromDBError_Nil(t *testing.T) {
	assert.Nil(t, testRegistry.FromDBError(nil))

	// typed-nil（接口非 nil、底层指针为 nil）按无错误处理，不映射成 errorx.CodeDBError。
	var typedNil *errorx.Error
	assert.Nil(t, testRegistry.FromDBError(typedNil))
	assert.Nil(t, testRegistry.FromDBError(typedNil, "ignored"))
}

func TestFromDBError_AlreadyError(t *testing.T) {
	original := testRegistry.New(errorx.CodeResourceNotFound, "资源不存在")
	mapped := testRegistry.FromDBError(original)
	assert.Same(t, original, mapped)

	// 带自定义 msg 时覆盖并返回 Clone
	overridden := testRegistry.FromDBError(original, "用户不存在")
	assert.NotSame(t, original, overridden)
	assert.Equal(t, errorx.CodeResourceNotFound, overridden.Code())
	assert.Equal(t, "用户不存在", overridden.Msg())
}

func TestFromDBError_RecordNotFound(t *testing.T) {
	// errDBRecordNotFound
	err1 := testRegistry.FromDBError(errDBRecordNotFound)
	assert.NotNil(t, err1)
	assert.Equal(t, errorx.CodeResourceNotFound, err1.Code())
	assert.Equal(t, "请求的资源不存在", err1.Msg())
	assert.Empty(t, err1.Stack(), "1000041 属客户端错误，默认不记录堆栈")
	assert.True(t, errors.Is(err1, errDBRecordNotFound))
	assert.True(t, IsRecordNotFound(err1))

	// 原生 errDBRecordNotFound 直接判断
	assert.True(t, IsRecordNotFound(errDBRecordNotFound))

	// sql.ErrNoRows
	err2 := testRegistry.FromDBError(sql.ErrNoRows, "指定用户不存在")
	assert.NotNil(t, err2)
	assert.Equal(t, errorx.CodeResourceNotFound, err2.Code())
	assert.Equal(t, "指定用户不存在", err2.Msg())
	assert.True(t, IsRecordNotFound(err2))
	assert.True(t, IsRecordNotFound(sql.ErrNoRows))

	// 驱动原生文本特征
	driverErr := errors.New("sql: no rows in result set")
	err3 := testRegistry.FromDBError(driverErr)
	assert.Equal(t, errorx.CodeResourceNotFound, err3.Code())
	assert.True(t, IsRecordNotFound(err3))
	assert.True(t, IsRecordNotFound(driverErr))

	// 包装后的原生错误
	wrappedErr := errors.New("wrapped: " + errDBRecordNotFound.Error())
	assert.True(t, IsRecordNotFound(wrappedErr))

	// 非 RecordNotFound
	assert.False(t, IsRecordNotFound(nil))
	assert.False(t, IsRecordNotFound(errors.New("connection failed")))
	assert.False(t, IsRecordNotFound(testRegistry.New(errorx.CodeInvalidParam, "")))
}

func TestFromDBError_Constraints(t *testing.T) {
	// errDBDuplicatedKey
	dupErr := testRegistry.FromDBError(errDBDuplicatedKey)
	assert.Equal(t, errorx.CodeDuplicatedKey, dupErr.Code())
	assert.True(t, IsDuplicatedKey(dupErr))
	assert.True(t, IsDuplicatedKey(errDBDuplicatedKey))

	// 驱动原生唯一键冲突文本
	driverDup := errors.New("Error 1062: Duplicate entry 'admin' for key 'users.idx_username'")
	assert.Equal(t, errorx.CodeDuplicatedKey, testRegistry.FromDBError(driverDup).Code())
	assert.True(t, IsDuplicatedKey(driverDup))

	// 非 DuplicatedKey
	assert.False(t, IsDuplicatedKey(nil))
	assert.False(t, IsDuplicatedKey(errors.New("random error")))

	// errDBForeignKeyViolated
	fkErr := testRegistry.FromDBError(errDBForeignKeyViolated)
	assert.Equal(t, errorx.CodeForeignKeyViolated, fkErr.Code())
	assert.True(t, IsForeignKeyViolated(fkErr))
	assert.True(t, IsForeignKeyViolated(errDBForeignKeyViolated))

	// 驱动原生外键约束文本
	driverFK := errors.New("violates foreign key constraint 'fk_users_role'")
	assert.Equal(t, errorx.CodeForeignKeyViolated, testRegistry.FromDBError(driverFK).Code())
	assert.True(t, IsForeignKeyViolated(driverFK))
	assert.False(t, IsForeignKeyViolated(nil))
	assert.False(t, IsForeignKeyViolated(errors.New("other error")))

	// errDBCheckConstraintViolated
	chkErr := testRegistry.FromDBError(errDBCheckConstraintViolated)
	assert.Equal(t, errorx.CodeCheckConstraintViolated, chkErr.Code())
	assert.True(t, IsCheckConstraintViolated(chkErr))
	assert.True(t, IsCheckConstraintViolated(errDBCheckConstraintViolated))

	// 驱动原生 check 约束文本
	driverChk := errors.New("error 3819: check constraint 'chk_age' is violated")
	assert.Equal(t, errorx.CodeCheckConstraintViolated, testRegistry.FromDBError(driverChk).Code())
	assert.True(t, IsCheckConstraintViolated(driverChk))
	assert.False(t, IsCheckConstraintViolated(nil))
	assert.False(t, IsCheckConstraintViolated(errors.New("other error")))
}

func TestFromDBError_ContextErrors(t *testing.T) {
	cancelErr := testRegistry.FromDBError(context.Canceled)
	assert.Equal(t, errorx.CodeCanceled, cancelErr.Code())

	timeoutErr := testRegistry.FromDBError(context.DeadlineExceeded)
	assert.Equal(t, errorx.CodeDeadlineExceeded, timeoutErr.Code())
}

func TestFromDBError_SystemAndQueryErrors(t *testing.T) {
	txErr := testRegistry.FromDBError(errDBInvalidTransaction)
	assert.Equal(t, errorx.CodeInvalidTransaction, txErr.Code())

	whereErr := testRegistry.FromDBError(errDBMissingWhereClause)
	assert.Equal(t, errorx.CodeMissingWhereClause, whereErr.Code())

	notImplErr := testRegistry.FromDBError(errDBNotImplemented)
	assert.Equal(t, errorx.CodeNotImplemented, notImplErr.Code())

	dbConnErr := testRegistry.FromDBError(errDBInvalidDB)
	assert.Equal(t, errorx.CodeInvalidDB, dbConnErr.Code())

	// 未知数据库错误兜底为 errorx.CodeDBError
	unknownErr := testRegistry.FromDBError(errors.New("dial tcp 127.0.0.1:3306: connect: connection refused"))
	assert.Equal(t, errorx.CodeDBError, unknownErr.Code())
	assert.Equal(t, "数据服务异常", unknownErr.Msg())
}

type customBizCodeErr struct {
	code errorx.BizCode
	msg  string
}

func (e *customBizCodeErr) Error() string           { return e.msg }
func (e *customBizCodeErr) BizCode() errorx.BizCode { return e.code }

type customErrorCodeErr struct {
	code int
	msg  string
}

func (e *customErrorCodeErr) Error() string  { return e.msg }
func (e *customErrorCodeErr) ErrorCode() int { return e.code }

func TestFromDBError_InterfaceCoders(t *testing.T) {
	// 1. 测试 BizCoder 接口支持
	bizErr := &customBizCodeErr{code: errorx.CodeResourceNotFound, msg: "custom record not found"}
	mappedBizErr := testRegistry.FromDBError(bizErr)
	assert.Equal(t, errorx.CodeResourceNotFound, mappedBizErr.Code())
	assert.True(t, IsRecordNotFound(mappedBizErr))
	assert.True(t, IsRecordNotFound(bizErr))

	// 2. 测试 ErrorCoder 接口支持（返回整型，解耦 errorx）
	intErr := &customErrorCodeErr{code: int(errorx.CodeDuplicatedKey), msg: "custom duplicate key"}
	mappedIntErr := testRegistry.FromDBError(intErr)
	assert.Equal(t, errorx.CodeDuplicatedKey, mappedIntErr.Code())
	assert.True(t, IsDuplicatedKey(mappedIntErr))
	assert.True(t, IsDuplicatedKey(intErr))

	// 3. 测试外键与 Check 约束识别
	fkErr := &customErrorCodeErr{code: int(errorx.CodeForeignKeyViolated), msg: "custom fk error"}
	assert.Equal(t, errorx.CodeForeignKeyViolated, testRegistry.FromDBError(fkErr).Code())
	assert.True(t, IsForeignKeyViolated(fkErr))

	chkErr := &customBizCodeErr{code: errorx.CodeCheckConstraintViolated, msg: "custom chk error"}
	assert.Equal(t, errorx.CodeCheckConstraintViolated, testRegistry.FromDBError(chkErr).Code())
	assert.True(t, IsCheckConstraintViolated(chkErr))

	// 4. 包装嵌套错误 (wrapped error)
	wrappedErr := fmt.Errorf("repo query failed: %w", bizErr)
	mappedWrapped := testRegistry.FromDBError(wrappedErr)
	assert.Equal(t, errorx.CodeResourceNotFound, mappedWrapped.Code())
	assert.True(t, IsRecordNotFound(wrappedErr))

	// 5. 错误码返回 0 时回退到默认匹配机制
	zeroErr := &customErrorCodeErr{code: 0, msg: "no specific code"}
	mappedZero := testRegistry.FromDBError(zeroErr)
	assert.Equal(t, errorx.CodeDBError, mappedZero.Code())
}

// TestFromDBError_DriverDialectSamples 验证常见数据库方言（MySQL/PostgreSQL/SQLite）错误文本的识别样例。
// 文本匹配是最后一道兜底；新增方言或规则时请同步更新本测试。
func TestFromDBError_DriverDialectSamples(t *testing.T) {
	tests := []struct {
		name         string
		rawMsg       string
		expectedCode errorx.BizCode
		assertFn     func(error) bool
	}{
		// Duplicate key violations (MySQL, PostgreSQL, SQLite)
		{"MySQL 1062 duplicate", "Error 1062 (23000): Duplicate entry 'admin' for key 'users.idx_username'", errorx.CodeDuplicatedKey, IsDuplicatedKey},
		{"PostgreSQL 23505 duplicate", "ERROR: duplicate key value violates unique constraint \"users_pkey\" (SQLSTATE 23505)", errorx.CodeDuplicatedKey, IsDuplicatedKey},
		{"SQLite UNIQUE constraint", "UNIQUE constraint failed: users.username", errorx.CodeDuplicatedKey, IsDuplicatedKey},

		// Foreign key violations (MySQL, PostgreSQL, SQLite)
		{"MySQL 1451 FK", "Error 1451 (23000): Cannot delete or update a parent row: a foreign key constraint fails", errorx.CodeForeignKeyViolated, IsForeignKeyViolated},
		{"MySQL 1452 FK", "Error 1452 (23000): Cannot add or update a child row: a foreign key constraint fails", errorx.CodeForeignKeyViolated, IsForeignKeyViolated},
		{"PostgreSQL 23503 FK", "ERROR: insert or update on table \"user_roles\" violates foreign key constraint \"fk_role\" (SQLSTATE 23503)", errorx.CodeForeignKeyViolated, IsForeignKeyViolated},
		{"SQLite FK constraint", "constraint failed: foreign key", errorx.CodeForeignKeyViolated, IsForeignKeyViolated},

		// Check constraint violations (MySQL, PostgreSQL, SQLite)
		{"MySQL 3819 CHECK", "Error 3819 (HY000): Check constraint 'chk_age' is violated", errorx.CodeCheckConstraintViolated, IsCheckConstraintViolated},
		{"PostgreSQL 23514 CHECK", "ERROR: new row for relation \"users\" violates check constraint \"users_age_check\" (SQLSTATE 23514)", errorx.CodeCheckConstraintViolated, IsCheckConstraintViolated},
		{"SQLite CHECK constraint", "constraint failed: check", errorx.CodeCheckConstraintViolated, IsCheckConstraintViolated},

		// Record not found text
		{"Record not found exact", "record not found", errorx.CodeResourceNotFound, IsRecordNotFound},
		{"No rows in result set text", "sql: no rows in result set", errorx.CodeResourceNotFound, IsRecordNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rawErr := errors.New(tt.rawMsg)
			mapped := testRegistry.FromDBError(rawErr)
			assert.Equal(t, tt.expectedCode, mapped.Code(), "FromDBError should map %s to %v", tt.name, tt.expectedCode)
			assert.True(t, tt.assertFn(rawErr), "assertFn should recognize raw error for %s", tt.name)
			assert.True(t, tt.assertFn(mapped), "assertFn should recognize mapped error for %s", tt.name)
		})
	}
}

// TestFromDBError_BuiltinErrorTextContract 钉住常见 ORM 内置错误文案的映射规则
// （使用本地 sentinel，不引入任何 ORM 依赖）。
func TestFromDBError_BuiltinErrorTextContract(t *testing.T) {
	cases := []struct {
		err  error
		code errorx.BizCode
	}{
		{errDBRecordNotFound, errorx.CodeResourceNotFound},
		{errDBDuplicatedKey, errorx.CodeDuplicatedKey},
		{errDBForeignKeyViolated, errorx.CodeForeignKeyViolated},
		{errDBCheckConstraintViolated, errorx.CodeCheckConstraintViolated},
		{errDBMissingWhereClause, errorx.CodeMissingWhereClause},
		{errDBPrimaryKeyRequired, errorx.CodePrimaryKeyRequired},
		{errDBModelValueRequired, errorx.CodeModelValueRequired},
		{errDBModelAccessibleFieldsRequired, errorx.CodeModelAccessibleFieldsRequired},
		{errDBSubQueryRequired, errorx.CodeSubQueryRequired},
		{errDBUnsupportedDriver, errorx.CodeUnsupportedDriver},
		{errDBUnsupportedDataType, errorx.CodeInvalidData},
		{errDBInvalidData, errorx.CodeInvalidData},
		{errDBInvalidField, errorx.CodeInvalidField},
		{errDBEmptySlice, errorx.CodeEmptySlice},
		{errDBInvalidValue, errorx.CodeInvalidValue},
		{errDBInvalidValueOfLength, errorx.CodeInvalidValueOfLength},
		{errDBPreloadNotAllowed, errorx.CodePreloadNotAllowed},
		{errDBInvalidTransaction, errorx.CodeInvalidTransaction},
		{errDBNotImplemented, errorx.CodeNotImplemented},
		{errDBUnsupportedRelation, errorx.CodeUnsupportedRelation},
		{errDBRegistered, errorx.CodeRegistered},
		{errDBDryRunModeUnsupported, errorx.CodeDryRunModeUnsupported},
		{errDBInvalidDB, errorx.CodeInvalidDB},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			mapped := testRegistry.FromDBError(tc.err)
			assert.Equal(t, tc.code, mapped.Code(), "内置文案 %q 的映射结果发生变化，请同步 textRules", tc.err.Error())
			// 文案契约同时用于 IsRecordNotFound 等便捷判断。
			if tc.code == errorx.CodeResourceNotFound {
				assert.True(t, IsRecordNotFound(tc.err))
			}
		})
	}
}
