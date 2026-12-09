package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultPageSize is applied when a list request omits page_size.
	DefaultPageSize = 20
	// MaxPageSize caps how many rows a single list request can return.
	MaxPageSize = 100
	// MaxFilterInValues caps how many values a single in/not in filter may carry.
	MaxFilterInValues = 500
	// MaxFilterCount caps how many filter entries a single list request may carry.
	MaxFilterCount = 100
	// MaxOrderTerms caps how many terms a single order_by clause may carry.
	MaxOrderTerms = 8
)

// ListOptions is the shared pagination, filtering, and ordering input for repository
// list queries. Storage-layer details such as preloads and column allowlists stay in
// the repository layer and must not leak into the biz-layer contract.
//
// Filters and OrderBy are untrusted client input: repositories must pass them through
// ValidateListFilters and ValidateListOrder (with the same []ListFilterField allowlist)
// before they reach SQL generation.
type ListOptions struct {
	Offset   int
	PageSize int
	Filters  []ListFilter
	// OrderBy is a comma-separated ORDER BY clause ("created_at desc, id asc").
	// It must be validated with ValidateListOrder against the resource field
	// declarations; the raw string is never safe to interpolate unvalidated.
	OrderBy string
	// BaseConds carries mandatory conditions (for example tenant and row scope)
	// supplied by the server. It uses the repository's raw SQL/args form and must
	// never contain client input.
	BaseConds []any
}

// Normalize applies the default page size when it is unset and validates the
// pagination bounds. Invalid client values (negative offset or page size, or a
// page size above MaxPageSize) are rejected rather than silently rewritten.
func (o *ListOptions) Normalize() error {
	if o.PageSize == 0 {
		o.PageSize = DefaultPageSize
	}
	return ValidateListOptions(o.Offset, o.PageSize)
}

// ValidateListOptions enforces the storage-side list bounds (defense in depth: the biz layer
// validates too, but repos must never accept an unbounded query).
func ValidateListOptions(offset, pageSize int) error {
	if offset < 0 {
		return fmt.Errorf("%w: offset must be non-negative, got %d", ErrInvalidListOption, offset)
	}
	if pageSize <= 0 {
		return fmt.Errorf("%w: page_size must be positive, got %d", ErrInvalidListOption, pageSize)
	}
	if pageSize > MaxPageSize {
		return fmt.Errorf("%w: page_size cannot exceed %d, got %d", ErrInvalidListOption, MaxPageSize, pageSize)
	}
	return nil
}

// ValidateListOrder validates a comma-separated ORDER BY clause against the same
// []ListFilterField declarations used for filters. Each term must be a declared
// field name, optionally followed by "asc" or "desc" (case-insensitive):
//
//	"created_at desc, id asc"
//
// Unknown fields, malformed terms, more than MaxOrderTerms terms and any other
// SQL tokens are rejected, so a validated string contains only allowlisted
// identifiers and the asc/desc keywords. An empty clause is valid.
func ValidateListOrder(orderBy string, fields []ListFilterField) error {
	orderBy = strings.TrimSpace(orderBy)
	if orderBy == "" {
		return nil
	}
	terms := strings.Split(orderBy, ",")
	if len(terms) > MaxOrderTerms {
		return fmt.Errorf("%w: order_by accepts at most %d terms, got %d", ErrInvalidListOption, MaxOrderTerms, len(terms))
	}
	for _, rawTerm := range terms {
		term := strings.TrimSpace(rawTerm)
		if term == "" {
			return fmt.Errorf("%w: order_by contains an empty term", ErrInvalidListOption)
		}
		parts := strings.Fields(term)
		if len(parts) == 0 || len(parts) > 2 {
			return fmt.Errorf("%w: order_by term %q must be \"<field> [asc|desc]\"", ErrInvalidListOption, term)
		}
		name := parts[0]
		declared := false
		for i := range fields {
			if fields[i].Name == name {
				declared = true
				break
			}
		}
		if !declared {
			return fmt.Errorf("%w: order_by field %q is not declared", ErrInvalidListOption, name)
		}
		if len(parts) == 2 {
			direction := strings.ToLower(parts[1])
			if direction != "asc" && direction != "desc" {
				return fmt.Errorf("%w: order_by direction %q must be \"asc\" or \"desc\"", ErrInvalidListOption, parts[1])
			}
		}
	}
	return nil
}

// ErrInvalidListOption is returned when a client-supplied list option (such as filter,
// order_by, offset or page_size) is malformed or references a field outside the allowlist.
// MapError and RunDBOp classify errors wrapping this sentinel as errorx.CodeInvalidParam
// (HTTP 400) rather than as a database failure.
var ErrInvalidListOption = errors.New("invalid list query option")

// ListFilterOp is the constrained set of AIP-160 comparison operators supported by the system.
type ListFilterOp string

// Supported list filter operators.
const (
	ListFilterEquals        ListFilterOp = "="
	ListFilterNotEquals     ListFilterOp = "!="
	ListFilterContains      ListFilterOp = "contains"
	ListFilterGreaterThan   ListFilterOp = ">"
	ListFilterGreaterEquals ListFilterOp = ">="
	ListFilterLessThan      ListFilterOp = "<"
	ListFilterLessEquals    ListFilterOp = "<="
	ListFilterIn            ListFilterOp = "in"
	ListFilterNotIn         ListFilterOp = "not in"
	ListFilterIsNull        ListFilterOp = "is null"
	ListFilterIsNotNull     ListFilterOp = "is not null"
)

// ListFilterType is the declared type of a filterable field.
type ListFilterType string

// Supported list filter field types.
const (
	ListFilterString ListFilterType = "string"
	ListFilterBool   ListFilterType = "bool"
	ListFilterUint   ListFilterType = "uint"
	ListFilterInt    ListFilterType = "int"
	ListFilterFloat  ListFilterType = "float"
	ListFilterTime   ListFilterType = "time"
)

// ListFilterField declares a filterable field and the operators it accepts.
// Exported per resource so the transport layer can type-check AIP filters.
type ListFilterField struct {
	Name string
	Type ListFilterType
	Ops  []ListFilterOp
}

// ListFilter is a single, already type-checked filter comparison.
type ListFilter struct {
	Field string
	Op    ListFilterOp
	Value any
}

// ValidateListFilters re-validates parsed filters against the resource declarations
// (defense in depth: the storage layer must never receive an undeclared field or operator).
// At most MaxFilterCount filters are accepted.
func ValidateListFilters(filters []ListFilter, fields []ListFilterField) error {
	if len(filters) > MaxFilterCount {
		return fmt.Errorf("%w: at most %d filters are allowed, got %d", ErrInvalidListOption, MaxFilterCount, len(filters))
	}
	for _, filter := range filters {
		var declaration *ListFilterField
		for i := range fields {
			if fields[i].Name == filter.Field {
				declaration = &fields[i]
				break
			}
		}
		if declaration == nil {
			return fmt.Errorf("%w: field %q is not filterable", ErrInvalidListOption, filter.Field)
		}
		allowed := slices.Contains(declaration.Ops, filter.Op)
		if !allowed {
			return fmt.Errorf("%w: operator %q is not allowed on field %q", ErrInvalidListOption, filter.Op, filter.Field)
		}
		if err := ValidateFilterValue(filter, *declaration); err != nil {
			return err
		}
	}
	return nil
}

// ValidateFilterValue validates the value of a filter against the declared field type.
func ValidateFilterValue(filter ListFilter, field ListFilterField) error {
	if err := validateDeclaredType(field); err != nil {
		return err
	}
	if filter.Field != "" && filter.Field != field.Name {
		return fmt.Errorf("%w: filter field %q does not match declared field %q", ErrInvalidListOption, filter.Field, field.Name)
	}
	if err := validateFilterOpForType(field, filter.Op); err != nil {
		return err
	}
	if filter.Op == ListFilterIsNull || filter.Op == ListFilterIsNotNull {
		return nil
	}
	if filter.Op == ListFilterIn || filter.Op == ListFilterNotIn {
		if filter.Value == nil {
			return fmt.Errorf("%w: field %q with %q operator expects a non-empty slice", ErrInvalidListOption, field.Name, filter.Op)
		}
		rv := reflect.ValueOf(filter.Value)
		if (rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array) || rv.Len() == 0 {
			return fmt.Errorf("%w: field %q with %q operator expects a non-empty slice", ErrInvalidListOption, field.Name, filter.Op)
		}
		if rv.Len() > MaxFilterInValues {
			return fmt.Errorf("%w: field %q with %q operator accepts at most %d values, got %d", ErrInvalidListOption, field.Name, filter.Op, MaxFilterInValues, rv.Len())
		}
		for i := 0; i < rv.Len(); i++ {
			if err := validateSingleFilterValue(rv.Index(i).Interface(), field); err != nil {
				return err
			}
		}
		return nil
	}
	return validateSingleFilterValue(filter.Value, field)
}

// validateFilterOpForType rejects operators that do not make sense for the
// declared field type (for example contains on an int, or > on a string).
// Equality, set membership and null checks are type-agnostic; the value itself
// is validated by validateSingleFilterValue.
func validateFilterOpForType(field ListFilterField, op ListFilterOp) error {
	switch op {
	case ListFilterEquals, ListFilterNotEquals, ListFilterIn, ListFilterNotIn,
		ListFilterIsNull, ListFilterIsNotNull:
		return nil
	case ListFilterContains:
		if field.Type == ListFilterString {
			return nil
		}
	case ListFilterGreaterThan, ListFilterGreaterEquals, ListFilterLessThan, ListFilterLessEquals:
		switch field.Type {
		case ListFilterUint, ListFilterInt, ListFilterFloat, ListFilterTime:
			return nil
		}
	default:
		return fmt.Errorf("%w: operator %q is not supported", ErrInvalidListOption, op)
	}
	return fmt.Errorf("%w: operator %q is not valid for %s field %q", ErrInvalidListOption, op, field.Type, field.Name)
}

func validateDeclaredType(field ListFilterField) error {
	switch field.Type {
	case ListFilterString, ListFilterBool, ListFilterUint, ListFilterInt, ListFilterFloat, ListFilterTime:
		return nil
	default:
		return fmt.Errorf("%w: field %q has an unsupported type", ErrInvalidListOption, field.Name)
	}
}

func validateSingleFilterValue(val any, field ListFilterField) error {
	switch field.Type {
	case ListFilterString:
		if _, ok := val.(string); !ok {
			return fmt.Errorf("%w: field %q expects a string", ErrInvalidListOption, field.Name)
		}
	case ListFilterBool:
		if _, ok := val.(bool); !ok {
			return fmt.Errorf("%w: field %q expects a bool", ErrInvalidListOption, field.Name)
		}
	case ListFilterUint:
		return validateUintFilterValue(val, field)
	case ListFilterInt:
		return validateIntFilterValue(val, field)
	case ListFilterFloat:
		return validateFloatFilterValue(val, field)
	case ListFilterTime:
		return validateTimeFilterValue(val, field)
	default:
		return fmt.Errorf("%w: field %q has an unsupported type", ErrInvalidListOption, field.Name)
	}
	return nil
}

func validateIntFilterValue(val any, field ListFilterField) error {
	switch v := val.(type) {
	case int, int64, int32, int16, int8:
		return nil
	case uint:
		if uint64(v) > math.MaxInt64 {
			return fmt.Errorf("%w: field %q integer value overflows int64", ErrInvalidListOption, field.Name)
		}
		return nil
	case uint64:
		if v > math.MaxInt64 {
			return fmt.Errorf("%w: field %q integer value overflows int64", ErrInvalidListOption, field.Name)
		}
		return nil
	case uint32, uint16, uint8:
		return nil
	case float32:
		return validateIntFilterValue(float64(v), field)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return fmt.Errorf("%w: field %q expects an integer", ErrInvalidListOption, field.Name)
		}
		if v < -(1<<63) || v >= 1<<63 {
			return fmt.Errorf("%w: field %q integer value overflows int64", ErrInvalidListOption, field.Name)
		}
		return nil
	case json.Number:
		return validateJSONNumberInt(v, field)
	default:
		return fmt.Errorf("%w: field %q expects an integer", ErrInvalidListOption, field.Name)
	}
}

func validateJSONNumberInt(n json.Number, field ListFilterField) error {
	if _, err := strconv.ParseInt(string(n), 10, 64); err == nil {
		return nil
	}
	f, err := strconv.ParseFloat(string(n), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
		return fmt.Errorf("%w: field %q expects an integer", ErrInvalidListOption, field.Name)
	}
	if f < -(1<<63) || f >= 1<<63 {
		return fmt.Errorf("%w: field %q integer value overflows int64", ErrInvalidListOption, field.Name)
	}
	return nil
}

func validateUintFilterValue(val any, field ListFilterField) error {
	switch v := val.(type) {
	case uint, uint64, uint32, uint16, uint8:
		return nil
	case int:
		if v < 0 {
			return fmt.Errorf("%w: field %q expects a non-negative integer", ErrInvalidListOption, field.Name)
		}
		return nil
	case int64:
		if v < 0 {
			return fmt.Errorf("%w: field %q expects a non-negative integer", ErrInvalidListOption, field.Name)
		}
		return nil
	case int32:
		if v < 0 {
			return fmt.Errorf("%w: field %q expects a non-negative integer", ErrInvalidListOption, field.Name)
		}
		return nil
	case int16:
		if v < 0 {
			return fmt.Errorf("%w: field %q expects a non-negative integer", ErrInvalidListOption, field.Name)
		}
		return nil
	case int8:
		if v < 0 {
			return fmt.Errorf("%w: field %q expects a non-negative integer", ErrInvalidListOption, field.Name)
		}
		return nil
	case float32:
		return validateUintFilterValue(float64(v), field)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return fmt.Errorf("%w: field %q expects an integer", ErrInvalidListOption, field.Name)
		}
		if v < 0 {
			return fmt.Errorf("%w: field %q expects a non-negative integer", ErrInvalidListOption, field.Name)
		}
		if v >= 1<<64 {
			return fmt.Errorf("%w: field %q integer value overflows uint64", ErrInvalidListOption, field.Name)
		}
		return nil
	case json.Number:
		return validateJSONNumberUint(v, field)
	default:
		return fmt.Errorf("%w: field %q expects an integer", ErrInvalidListOption, field.Name)
	}
}

func validateJSONNumberUint(n json.Number, field ListFilterField) error {
	if _, err := strconv.ParseUint(string(n), 10, 64); err == nil {
		return nil
	}
	f, err := strconv.ParseFloat(string(n), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
		return fmt.Errorf("%w: field %q expects an integer", ErrInvalidListOption, field.Name)
	}
	if f < 0 {
		return fmt.Errorf("%w: field %q expects a non-negative integer", ErrInvalidListOption, field.Name)
	}
	if f >= 1<<64 {
		return fmt.Errorf("%w: field %q integer value overflows uint64", ErrInvalidListOption, field.Name)
	}
	return nil
}

func validateFloatFilterValue(val any, field ListFilterField) error {
	switch v := val.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("%w: field %q expects a finite float", ErrInvalidListOption, field.Name)
		}
	case float32:
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("%w: field %q expects a finite float", ErrInvalidListOption, field.Name)
		}
	case int, int64, int32, int16, int8, uint, uint64, uint32, uint16, uint8:
		return nil
	case json.Number:
		f, err := strconv.ParseFloat(string(v), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("%w: field %q expects a finite float", ErrInvalidListOption, field.Name)
		}
	default:
		return fmt.Errorf("%w: field %q expects a float", ErrInvalidListOption, field.Name)
	}
	return nil
}

func validateTimeFilterValue(val any, field ListFilterField) error {
	switch v := val.(type) {
	case time.Time:
		if v.IsZero() {
			return fmt.Errorf("%w: field %q expects a non-zero time", ErrInvalidListOption, field.Name)
		}
	case *time.Time:
		if v == nil || v.IsZero() {
			return fmt.Errorf("%w: field %q expects a non-zero time", ErrInvalidListOption, field.Name)
		}
	case string:
		if !isValidTimeString(v) {
			return fmt.Errorf("%w: field %q expects a valid time (RFC3339 or YYYY-MM-DD[ HH:MM:SS])", ErrInvalidListOption, field.Name)
		}
	default:
		return fmt.Errorf("%w: field %q expects a time.Time or time string", ErrInvalidListOption, field.Name)
	}
	return nil
}

func isValidTimeString(s string) bool {
	if s == "" {
		return false
	}
	for _, layout := range []string{
		time.RFC3339,
		time.RFC3339Nano,
		time.DateTime,
		time.DateOnly,
	} {
		if _, err := time.Parse(layout, s); err == nil {
			return true
		}
	}
	return false
}

// StringFilterOps is the operator set accepted for string fields.
func StringFilterOps() []ListFilterOp {
	return []ListFilterOp{ListFilterEquals, ListFilterNotEquals, ListFilterContains}
}

// EqualityFilterOps is the operator set accepted for bool fields.
func EqualityFilterOps() []ListFilterOp {
	return []ListFilterOp{ListFilterEquals, ListFilterNotEquals}
}

// NumericFilterOps is the operator set accepted for numeric fields.
func NumericFilterOps() []ListFilterOp {
	return []ListFilterOp{
		ListFilterEquals, ListFilterNotEquals,
		ListFilterGreaterThan, ListFilterGreaterEquals,
		ListFilterLessThan, ListFilterLessEquals,
	}
}

// IntFilterOps is the operator set accepted for signed integer fields.
func IntFilterOps() []ListFilterOp {
	return NumericFilterOps()
}

// FloatFilterOps is the operator set accepted for floating-point fields.
func FloatFilterOps() []ListFilterOp {
	return NumericFilterOps()
}

// TimeFilterOps is the operator set accepted for time/timestamp fields.
func TimeFilterOps() []ListFilterOp {
	return NumericFilterOps()
}

// SetFilterOps returns the set membership operators (in, not in).
func SetFilterOps() []ListFilterOp {
	return []ListFilterOp{ListFilterIn, ListFilterNotIn}
}

// NullFilterOps returns the nullability check operators (is null, is not null).
func NullFilterOps() []ListFilterOp {
	return []ListFilterOp{ListFilterIsNull, ListFilterIsNotNull}
}
