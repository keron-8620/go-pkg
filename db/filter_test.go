package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/keron-8620/go-pkg/errorx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testFilterFields() []ListFilterField {
	return []ListFilterField{
		{Name: "id", Type: ListFilterInt, Ops: withAllOps(NumericFilterOps())},
		{Name: "created_at", Type: ListFilterTime, Ops: withAllOps(TimeFilterOps())},
		{Name: "name", Type: ListFilterString, Ops: withAllOps(StringFilterOps())},
		{Name: "active", Type: ListFilterBool, Ops: withAllOps(EqualityFilterOps())},
		{Name: "signed", Type: ListFilterInt, Ops: IntFilterOps()},
		{Name: "score", Type: ListFilterFloat, Ops: FloatFilterOps()},
		// Intentionally over-permissive declarations used to prove that the
		// op/type matrix rejects operators that do not fit the field type.
		{Name: "bad_int", Type: ListFilterInt, Ops: []ListFilterOp{ListFilterContains}},
		{Name: "bad_string", Type: ListFilterString, Ops: []ListFilterOp{ListFilterGreaterThan}},
	}
}

// withAllOps combines the type-specific operators with the generic set and null
// operators, mirroring how resources declare a field.
func withAllOps(ops []ListFilterOp) []ListFilterOp {
	out := append([]ListFilterOp(nil), ops...)
	out = append(out, SetFilterOps()...)
	out = append(out, NullFilterOps()...)
	return out
}

func TestListOptionsNormalize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		offset       int
		pageSize     int
		wantPageSize int
		wantErr      string
	}{
		{name: "defaults zero page size", wantPageSize: DefaultPageSize},
		{name: "keeps explicit values", offset: 5, pageSize: MaxPageSize, wantPageSize: MaxPageSize},
		{name: "rejects negative page size", pageSize: -1, wantPageSize: -1, wantErr: "page_size must be positive"},
		{name: "rejects negative offset", offset: -1, pageSize: 10, wantPageSize: 10, wantErr: "offset must be non-negative"},
		{name: "rejects page size over max", pageSize: MaxPageSize + 1, wantPageSize: MaxPageSize + 1, wantErr: "page_size cannot exceed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := &ListOptions{Offset: tt.offset, PageSize: tt.pageSize}
			err := opts.Normalize()
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.ErrorIs(t, err, ErrInvalidListOption)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantPageSize, opts.PageSize)
		})
	}
}

func TestValidateListOptions(t *testing.T) {
	t.Parallel()

	assert.NoError(t, ValidateListOptions(0, 1))
	assert.NoError(t, ValidateListOptions(10, MaxPageSize))
	assert.ErrorIs(t, ValidateListOptions(-1, 10), ErrInvalidListOption)
	assert.ErrorIs(t, ValidateListOptions(0, 0), ErrInvalidListOption)
	assert.ErrorIs(t, ValidateListOptions(0, MaxPageSize+1), ErrInvalidListOption)
}

func TestValidateListOrder(t *testing.T) {
	t.Parallel()

	fields := testFilterFields()
	valid := []string{
		"",
		"id",
		"id asc",
		"id ASC",
		"id desc, name asc",
		"  created_at  desc  ",
	}
	for _, orderBy := range valid {
		assert.NoError(t, ValidateListOrder(orderBy, fields), "order_by %q should be valid", orderBy)
	}

	invalid := []struct {
		orderBy string
		want    string
	}{
		{orderBy: "unknown", want: "not declared"},
		{orderBy: "id, unknown", want: "not declared"},
		{orderBy: "id sideways", want: "direction"},
		{orderBy: "id; DROP TABLE users", want: "order_by term"},
		{orderBy: "id desc, (select 1)", want: "not declared"},
		{orderBy: "id,,name", want: "empty term"},
		{orderBy: "id asc extra", want: "order_by term"},
	}
	for _, tt := range invalid {
		err := ValidateListOrder(tt.orderBy, fields)
		require.ErrorContains(t, err, tt.want, "order_by %q", tt.orderBy)
		assert.ErrorIs(t, err, ErrInvalidListOption)
	}
}

func TestValidateListFilters(t *testing.T) {
	t.Parallel()

	fields := testFilterFields()
	longIn := make([]string, MaxFilterInValues+1)
	for i := range longIn {
		longIn[i] = "v"
	}

	tests := []struct {
		name    string
		filters []ListFilter
		wantErr string
	}{
		{name: "empty", filters: nil},
		{name: "string contains", filters: []ListFilter{{Field: "name", Op: ListFilterContains, Value: "a"}}},
		{name: "string in", filters: []ListFilter{{Field: "name", Op: ListFilterIn, Value: []string{"a", "b"}}}},
		{name: "int greater than", filters: []ListFilter{{Field: "id", Op: ListFilterGreaterThan, Value: 1}}},
		{name: "int in", filters: []ListFilter{{Field: "id", Op: ListFilterIn, Value: []int{1, 2}}}},
		{name: "bool equals", filters: []ListFilter{{Field: "active", Op: ListFilterEquals, Value: true}}},
		{name: "time greater than", filters: []ListFilter{{Field: "created_at", Op: ListFilterGreaterThan, Value: time.Now()}}},
		{name: "null check ignores value", filters: []ListFilter{{Field: "name", Op: ListFilterIsNull}}},
		{name: "unknown field", filters: []ListFilter{{Field: "missing", Op: ListFilterEquals, Value: 1}}, wantErr: "not filterable"},
		{name: "undeclared operator", filters: []ListFilter{{Field: "name", Op: ListFilterGreaterThan, Value: "a"}}, wantErr: "not allowed"},
		{name: "contains on int", filters: []ListFilter{{Field: "bad_int", Op: ListFilterContains, Value: 1}}, wantErr: "not valid for int"},
		{name: "greater than on string", filters: []ListFilter{{Field: "bad_string", Op: ListFilterGreaterThan, Value: "a"}}, wantErr: "not valid for string"},
		{name: "in with nil", filters: []ListFilter{{Field: "name", Op: ListFilterIn}}, wantErr: "non-empty slice"},
		{name: "in with empty slice", filters: []ListFilter{{Field: "name", Op: ListFilterIn, Value: []string{}}}, wantErr: "non-empty slice"},
		{name: "in with scalar", filters: []ListFilter{{Field: "name", Op: ListFilterIn, Value: "a"}}, wantErr: "non-empty slice"},
		{name: "in too long", filters: []ListFilter{{Field: "name", Op: ListFilterIn, Value: longIn}}, wantErr: "at most"},
		{name: "in wrong element type", filters: []ListFilter{{Field: "name", Op: ListFilterIn, Value: []int{1, 2}}}, wantErr: "expects a string"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateListFilters(tt.filters, fields)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
			assert.ErrorIs(t, err, ErrInvalidListOption)
		})
	}
}

func TestValidateListFilterCount(t *testing.T) {
	t.Parallel()

	fields := testFilterFields()
	atLimit := make([]ListFilter, MaxFilterCount)
	for i := range atLimit {
		atLimit[i] = ListFilter{Field: "id", Op: ListFilterEquals, Value: 1}
	}
	require.NoError(t, ValidateListFilters(atLimit, fields))

	tooMany := make([]ListFilter, MaxFilterCount+1)
	for i := range tooMany {
		tooMany[i] = ListFilter{Field: "id", Op: ListFilterEquals, Value: 1}
	}
	err := ValidateListFilters(tooMany, fields)
	require.ErrorContains(t, err, "at most 100 filters")
	assert.ErrorIs(t, err, ErrInvalidListOption)
}

func TestValidateListOrderCount(t *testing.T) {
	t.Parallel()

	fields := testFilterFields()
	terms := make([]string, MaxOrderTerms)
	for i := range terms {
		terms[i] = "id"
	}
	require.NoError(t, ValidateListOrder(strings.Join(terms, ","), fields))

	terms = append(terms, "id")
	err := ValidateListOrder(strings.Join(terms, ","), fields)
	require.ErrorContains(t, err, "at most 8 terms")
	assert.ErrorIs(t, err, ErrInvalidListOption)
}

func TestValidateFilterValueJSONNumbers(t *testing.T) {
	t.Parallel()

	fields := testFilterFields()
	var decoded struct {
		Value any `json:"value"`
	}

	require.NoError(t, json.Unmarshal([]byte(`{"value":1}`), &decoded))
	require.NoError(t, ValidateListFilters([]ListFilter{{Field: "id", Op: ListFilterEquals, Value: decoded.Value}}, fields))

	require.NoError(t, json.Unmarshal([]byte(`{"value":1.0}`), &decoded))
	require.NoError(t, ValidateListFilters([]ListFilter{{Field: "id", Op: ListFilterEquals, Value: decoded.Value}}, fields))

	require.NoError(t, json.Unmarshal([]byte(`{"value":1.5}`), &decoded))
	err := ValidateListFilters([]ListFilter{{Field: "id", Op: ListFilterEquals, Value: decoded.Value}}, fields)
	require.ErrorContains(t, err, "expects an integer")
	assert.ErrorIs(t, err, ErrInvalidListOption)

	require.NoError(t, ValidateListFilters([]ListFilter{{
		Field: "id", Op: ListFilterIn,
		Value: []any{json.Number("1"), json.Number("2.0")},
	}}, fields))
}

func TestValidateFilterValueTypes(t *testing.T) {
	t.Parallel()

	now := time.Now()
	tests := []struct {
		name    string
		field   ListFilterField
		value   any
		wantErr string
	}{
		{name: "string ok", field: ListFilterField{Name: "s", Type: ListFilterString, Ops: StringFilterOps()}, value: "x"},
		{name: "string wrong type", field: ListFilterField{Name: "s", Type: ListFilterString}, value: 1, wantErr: "expects a string"},
		{name: "bool ok", field: ListFilterField{Name: "b", Type: ListFilterBool}, value: true},
		{name: "bool wrong type", field: ListFilterField{Name: "b", Type: ListFilterBool}, value: "true", wantErr: "expects a bool"},
		{name: "uint from int", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: int(3)},
		{name: "uint from uint64", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: uint64(3)},
		{name: "uint from uint32", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: uint32(3)},
		{name: "uint from uint16", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: uint16(3)},
		{name: "uint from uint8", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: uint8(3)},
		{name: "uint from int64", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: int64(3)},
		{name: "uint from int32", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: int32(3)},
		{name: "uint from int16", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: int16(3)},
		{name: "uint from int8", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: int8(3)},
		{name: "uint from float32", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: float32(3)},
		{name: "uint from float64", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: float64(3)},
		{name: "uint rejects negative", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: int(-1), wantErr: "non-negative integer"},
		{name: "uint rejects negative int64", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: int64(-1), wantErr: "non-negative integer"},
		{name: "uint rejects fractional float", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: float64(1.5), wantErr: "expects an integer"},
		{name: "uint rejects negative float", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: float64(-1), wantErr: "non-negative integer"},
		{name: "uint rejects float overflow", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: float64(1 << 64), wantErr: "overflows uint64"},
		{name: "uint rejects float", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: 1.5, wantErr: "expects an integer"},
		{name: "uint json number", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: json.Number("3")},
		{name: "uint json decimal", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: json.Number("3.0")},
		{name: "uint json negative", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: json.Number("-1"), wantErr: "non-negative integer"},
		{name: "uint json invalid", field: ListFilterField{Name: "u", Type: ListFilterUint}, value: json.Number("x"), wantErr: "expects an integer"},
		{name: "int from uint max", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: uint64(math.MaxInt64)},
		{name: "int from uint", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: uint(3)},
		{name: "int from uint32", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: uint32(3)},
		{name: "int from int64", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: int64(3)},
		{name: "int from int32", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: int32(3)},
		{name: "int from int16", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: int16(3)},
		{name: "int from int8", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: int8(3)},
		{name: "int from float64 integral", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: float64(3)},
		{name: "int from float32 integral", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: float32(3)},
		{name: "int rejects fractional float", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: float64(1.5), wantErr: "expects an integer"},
		{name: "int rejects float overflow", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: float64(1 << 63), wantErr: "overflows int64"},
		{name: "int json number", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: json.Number("3")},
		{name: "int json decimal", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: json.Number("3.0")},
		{name: "int json invalid", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: json.Number("x"), wantErr: "expects an integer"},
		{name: "int overflow", field: ListFilterField{Name: "i", Type: ListFilterInt}, value: uint64(math.MaxInt64) + 1, wantErr: "overflows int64"},
		{name: "float ok", field: ListFilterField{Name: "f", Type: ListFilterFloat}, value: 1.5},
		{name: "float from int", field: ListFilterField{Name: "f", Type: ListFilterFloat}, value: 2},
		{name: "float from float32", field: ListFilterField{Name: "f", Type: ListFilterFloat}, value: float32(1.5)},
		{name: "float from int64", field: ListFilterField{Name: "f", Type: ListFilterFloat}, value: int64(2)},
		{name: "float from uint", field: ListFilterField{Name: "f", Type: ListFilterFloat}, value: uint(2)},
		{name: "float json NaN", field: ListFilterField{Name: "f", Type: ListFilterFloat}, value: json.Number("NaN"), wantErr: "finite float"},
		{name: "float json number", field: ListFilterField{Name: "f", Type: ListFilterFloat}, value: json.Number("1.5")},
		{name: "float json invalid", field: ListFilterField{Name: "f", Type: ListFilterFloat}, value: json.Number("x"), wantErr: "finite float"},
		{name: "float NaN", field: ListFilterField{Name: "f", Type: ListFilterFloat}, value: math.NaN(), wantErr: "finite float"},
		{name: "float Inf", field: ListFilterField{Name: "f", Type: ListFilterFloat}, value: math.Inf(1), wantErr: "finite float"},
		{name: "time value", field: ListFilterField{Name: "t", Type: ListFilterTime}, value: now},
		{name: "time pointer", field: ListFilterField{Name: "t", Type: ListFilterTime}, value: &now},
		{name: "time string RFC3339", field: ListFilterField{Name: "t", Type: ListFilterTime}, value: "2024-01-02T03:04:05Z"},
		{name: "time string date", field: ListFilterField{Name: "t", Type: ListFilterTime}, value: "2024-01-02"},
		{name: "time zero", field: ListFilterField{Name: "t", Type: ListFilterTime}, value: time.Time{}, wantErr: "non-zero time"},
		{name: "time nil pointer", field: ListFilterField{Name: "t", Type: ListFilterTime}, value: (*time.Time)(nil), wantErr: "non-zero time"},
		{name: "time bad string", field: ListFilterField{Name: "t", Type: ListFilterTime}, value: "yesterday", wantErr: "valid time"},
		{name: "time wrong type", field: ListFilterField{Name: "t", Type: ListFilterTime}, value: 1, wantErr: "time.Time or time string"},
		{name: "unsupported field type", field: ListFilterField{Name: "x", Type: "uuid"}, value: "x", wantErr: "unsupported type"},
		{name: "unknown operator", field: ListFilterField{Name: "x", Type: ListFilterString}, value: "x", wantErr: "not supported"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			filter := ListFilter{Field: tt.field.Name, Op: ListFilterEquals, Value: tt.value}
			if tt.name == "unknown operator" {
				filter.Op = "~"
			}
			err := ValidateFilterValue(filter, tt.field)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
			assert.ErrorIs(t, err, ErrInvalidListOption)
		})
	}
}

func TestValidateFilterValueRejectsFieldMismatch(t *testing.T) {
	t.Parallel()

	err := ValidateFilterValue(ListFilter{Field: "other", Op: ListFilterEquals, Value: 1}, ListFilterField{Name: "id", Type: ListFilterInt, Ops: IntFilterOps()})
	require.ErrorContains(t, err, `filter field "other" does not match declared field "id"`)
	assert.ErrorIs(t, err, ErrInvalidListOption)
}

func TestValidateFilterValueOpTypeMatrix(t *testing.T) {
	t.Parallel()

	stringField := ListFilterField{Name: "s", Type: ListFilterString, Ops: StringFilterOps()}
	intField := ListFilterField{Name: "i", Type: ListFilterInt, Ops: NumericFilterOps()}
	boolField := ListFilterField{Name: "b", Type: ListFilterBool, Ops: EqualityFilterOps()}

	require.NoError(t, ValidateFilterValue(ListFilter{Field: "s", Op: ListFilterContains, Value: "a"}, stringField))
	require.NoError(t, ValidateFilterValue(ListFilter{Field: "i", Op: ListFilterGreaterThan, Value: 1}, intField))
	require.NoError(t, ValidateFilterValue(ListFilter{Field: "b", Op: ListFilterEquals, Value: true}, boolField))

	// contains and range operators are rejected on incompatible types even when
	// the field declaration accidentally lists them.
	require.ErrorContains(t, ValidateFilterValue(ListFilter{Field: "i", Op: ListFilterContains, Value: 1}, intField), "not valid for int")
	require.ErrorContains(t, ValidateFilterValue(ListFilter{Field: "s", Op: ListFilterLessThan, Value: "a"}, stringField), "not valid for string")

	// Generic operators are valid on every type.
	require.NoError(t, ValidateFilterValue(ListFilter{Field: "b", Op: ListFilterIn, Value: []bool{true}}, boolField))
}

func TestInvalidListOptionMapsToBadRequest(t *testing.T) {
	t.Parallel()

	raw := fmt.Errorf("%w: field %q is not filterable", ErrInvalidListOption, "password")
	mapped := MapError(raw)
	require.Error(t, mapped)
	assert.ErrorIs(t, mapped, ErrInvalidListOption)

	e, ok := errorx.FromError(mapped)
	require.True(t, ok)
	assert.Equal(t, errorx.CodeInvalidParam, e.Code())
	assert.Equal(t, 400, e.HTTPStatus())
}

func TestCustomMapperOverridesInvalidListOptionMapping(t *testing.T) {
	t.Parallel()

	reg := NewRegistry(errorx.Options{}, func(err error) (errorx.BizCode, bool) {
		if errors.Is(err, ErrInvalidListOption) {
			return errorx.CodeValidationFailed, true
		}
		return 0, false
	})
	got := reg.FromDBError(fmt.Errorf("%w: bad order_by", ErrInvalidListOption))
	require.NotNil(t, got)
	assert.Equal(t, errorx.CodeValidationFailed, got.Code())
}
