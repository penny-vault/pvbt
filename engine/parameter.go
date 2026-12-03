// Copyright 2021-2026
// SPDX-License-Identifier: Apache-2.0
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package engine

import (
	"encoding"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

var (
	stringSliceType     = reflect.TypeOf([]string(nil))
	textMarshalerType   = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
	textUnmarshalerType = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
)

// Parameter describes a single configurable field on a strategy struct.
type Parameter struct {
	Name        string            `json:"name"`
	FieldName   string            `json:"fieldName"`
	Description string            `json:"description,omitempty"`
	GoType      reflect.Type      `json:"-"`
	Default     string            `json:"default,omitempty"`
	Suggestions map[string]string `json:"suggestions,omitempty"` // preset name -> value
	Choices     []string          `json:"choices,omitempty"`     // allowed values; nil means any
	Min         *float64          `json:"min,omitempty"`         // nil means no minimum
	Max         *float64          `json:"max,omitempty"`         // nil means no maximum
}

// ParameterName returns the parameter name used for a strategy struct field.
// It prefers an explicit `pvbt` struct tag and otherwise derives a slug from
// the Go field name by converting PascalCase or camelCase to kebab-case (for
// example `RiskOn` becomes `risk-on`). This function is the single source of
// truth for field-to-parameter-name derivation; both the engine and the CLI
// call it so the names used in `describe`, cobra flags, and `--preset`
// lookups always agree.
func ParameterName(field reflect.StructField) string {
	if tag := field.Tag.Get("pvbt"); tag != "" {
		return tag
	}

	return toKebabCase(field.Name)
}

// IsTestOnlyField reports whether the given strategy struct field is marked as
// test-only via a `testonly:"true"` struct tag. Test-only fields are hidden
// from every user-facing surface (CLI flags, describe output, TUI, presets,
// study sweeps) and cannot be set through ApplyParams. They remain exported
// so that test code can assign them directly.
//
// The tag value must parse as a Go boolean. An unparseable value is a
// programming error in the strategy source code, so this function panics
// rather than silently treating it as false.
func IsTestOnlyField(field reflect.StructField) bool {
	raw, ok := field.Tag.Lookup("testonly")
	if !ok {
		return false
	}

	val, err := strconv.ParseBool(raw)
	if err != nil {
		panic(fmt.Sprintf("strategy field %s: invalid testonly tag %q: %v", field.Name, raw, err))
	}

	return val
}

// IsTextParameter reports whether the field is set from a single text value
// that is more than a plain string. That is the case when its type implements
// encoding.TextMarshaler and encoding.TextUnmarshaler, or when it is a
// []string with a `choices` tag.
func IsTextParameter(field reflect.StructField) bool {
	return implementsText(field.Type) || isChoiceList(field)
}

// implementsText reports whether the type converts itself to and from text.
func implementsText(fieldType reflect.Type) bool {
	pointerType := reflect.PointerTo(fieldType)

	return pointerType.Implements(textMarshalerType) && pointerType.Implements(textUnmarshalerType)
}

// isChoiceList reports whether the field holds any number of its choices.
func isChoiceList(field reflect.StructField) bool {
	_, hasChoices := field.Tag.Lookup("choices")

	return hasChoices && field.Type == stringSliceType
}

// matchChoice returns the choice that raw refers to, ignoring surrounding
// whitespace and, when there is no exact match, case.
func matchChoice(choices []string, raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if slices.Contains(choices, value) {
		return value, nil
	}

	for _, choice := range choices {
		if strings.EqualFold(choice, value) {
			return choice, nil
		}
	}

	return "", fmt.Errorf("%q is not one of the allowed values: %s", value, strings.Join(choices, ", "))
}

// parseChoiceList matches each value of a comma-separated selection against
// choices. Empty and repeated values are ignored.
func parseChoiceList(choices []string, raw string) ([]string, error) {
	selected := []string{}

	for _, value := range strings.Split(raw, ",") {
		if strings.TrimSpace(value) == "" {
			continue
		}

		choice, err := matchChoice(choices, value)
		if err != nil {
			return nil, err
		}

		if !slices.Contains(selected, choice) {
			selected = append(selected, choice)
		}
	}

	return selected, nil
}

// isBlankOptional reports whether raw leaves a field that has no default unset.
func isBlankOptional(field reflect.StructField, raw string) bool {
	return field.Tag.Get("default") == "" && strings.TrimSpace(raw) == ""
}

// SetTextParameter parses raw into fieldValue, the value of a text parameter
// field. A blank value clears a field that has no default. The field is left
// unchanged when raw is invalid.
func SetTextParameter(field reflect.StructField, fieldValue reflect.Value, raw string) error {
	if isChoiceList(field) {
		selected, err := parseChoiceList(ParameterChoices(field), raw)
		if err != nil {
			return err
		}

		fieldValue.Set(reflect.ValueOf(selected))

		return nil
	}

	if isBlankOptional(field, raw) {
		fieldValue.SetZero()
		return nil
	}

	parsed := reflect.New(field.Type)
	if err := parsed.Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(raw)); err != nil {
		return err
	}

	fieldValue.Set(parsed.Elem())

	return nil
}

// TextParameterString returns the text form of a text parameter field.
func TextParameterString(field reflect.StructField, fieldValue reflect.Value) (string, error) {
	if isChoiceList(field) {
		return strings.Join(fieldValue.Interface().([]string), ","), nil
	}

	// Copy the value so this also works on fields that are not addressable.
	current := reflect.New(field.Type)
	current.Elem().Set(fieldValue)

	text, err := current.Interface().(encoding.TextMarshaler).MarshalText()
	if err != nil {
		return "", err
	}

	return string(text), nil
}

// ParameterChoices returns the values allowed by a field's `choices` struct
// tag, or nil if the field does not declare one. A string field takes one of
// the choices; a []string field takes any number of them.
//
// A choices tag on any other field type, an empty choice, a comma in a []string
// choice, or a `default` outside the choices is a programming error in the
// strategy source code, so this function panics.
func ParameterChoices(field reflect.StructField) []string {
	raw, ok := field.Tag.Lookup("choices")
	if !ok {
		return nil
	}

	multiple := isChoiceList(field)
	if !multiple && (field.Type.Kind() != reflect.String || implementsText(field.Type)) {
		panic(fmt.Sprintf("strategy field %s: choices tag requires a string or []string field, not %s", field.Name, field.Type))
	}

	choices := strings.Split(raw, "|")
	for idx := range choices {
		choices[idx] = strings.TrimSpace(choices[idx])
		if choices[idx] == "" {
			panic(fmt.Sprintf("strategy field %s: choices tag %q contains an empty choice", field.Name, raw))
		}

		if multiple && strings.Contains(choices[idx], ",") {
			panic(fmt.Sprintf("strategy field %s: choice %q must not contain a comma", field.Name, choices[idx]))
		}
	}

	if def := field.Tag.Get("default"); def != "" {
		// Defaults of string fields are assigned as written, so they must
		// match a choice exactly.
		defaults := []string{def}
		if multiple {
			defaults = strings.Split(def, ",")
		}

		for _, value := range defaults {
			if !slices.Contains(choices, value) {
				panic(fmt.Sprintf("strategy field %s: invalid default: %q is not one of the allowed values: %s",
					field.Name, value, strings.Join(choices, ", ")))
			}
		}
	}

	return choices
}

// ParameterRange returns the limits set by a field's `min` and `max` struct
// tags. A nil limit means the value is unbounded on that side.
//
// A min or max tag on a field that is not an int or float64, a limit that is
// not a number, a min above the max, or a `default` outside the range is a
// programming error in the strategy source code, so this function panics.
func ParameterRange(field reflect.StructField) (minimum, maximum *float64) {
	minimum = parseLimit(field, "min")
	maximum = parseLimit(field, "max")

	if minimum != nil && maximum != nil && *minimum > *maximum {
		panic(fmt.Sprintf("strategy field %s: min %g is above max %g", field.Name, *minimum, *maximum))
	}

	if def := field.Tag.Get("default"); def != "" {
		if err := checkRange(minimum, maximum, def); err != nil {
			panic(fmt.Sprintf("strategy field %s: invalid default: %v", field.Name, err))
		}
	}

	return minimum, maximum
}

// parseLimit reads a min or max struct tag, returning nil if it is absent.
func parseLimit(field reflect.StructField, tag string) *float64 {
	raw, ok := field.Tag.Lookup(tag)
	if !ok {
		return nil
	}

	kind := field.Type.Kind()
	if (kind != reflect.Int && kind != reflect.Float64) || implementsText(field.Type) {
		panic(fmt.Sprintf("strategy field %s: %s tag requires an int or float64 field, not %s", field.Name, tag, field.Type))
	}

	limit, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(limit) {
		panic(fmt.Sprintf("strategy field %s: %s tag %q is not a number", field.Name, tag, raw))
	}

	return &limit
}

// checkRange reports an error if raw is not a number within the limits. Any
// value is accepted when both limits are nil.
func checkRange(minimum, maximum *float64, raw string) error {
	if minimum == nil && maximum == nil {
		return nil
	}

	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(value) {
		return fmt.Errorf("%q is not a number", raw)
	}

	if minimum != nil && value < *minimum {
		return fmt.Errorf("%s is below the minimum of %g", raw, *minimum)
	}

	if maximum != nil && value > *maximum {
		return fmt.Errorf("%s is above the maximum of %g", raw, *maximum)
	}

	return nil
}

// NormalizeParameterValue checks raw against a field's `choices`, `min`, and
// `max` tags or, for text parameters, its type's own parser. It returns the
// value to assign: the choice as declared for a string field with choices, and
// raw otherwise.
func NormalizeParameterValue(field reflect.StructField, raw string) (string, error) {
	if IsTextParameter(field) {
		return raw, SetTextParameter(field, reflect.New(field.Type).Elem(), raw)
	}

	if choices := ParameterChoices(field); choices != nil {
		if isBlankOptional(field, raw) {
			return "", nil
		}

		return matchChoice(choices, raw)
	}

	minimum, maximum := ParameterRange(field)

	return raw, checkRange(minimum, maximum, raw)
}

// toKebabCase converts a PascalCase or camelCase identifier to kebab-case.
// It inserts a hyphen before every upper-case rune that is not the first
// rune, then lower-cases the whole string.
func toKebabCase(s string) string {
	var result strings.Builder

	for idx, runeValue := range s {
		if idx > 0 && runeValue >= 'A' && runeValue <= 'Z' {
			result.WriteByte('-')
		}

		result.WriteRune(runeValue)
	}

	return strings.ToLower(result.String())
}

// StrategyParameters reflects over the strategy struct and returns metadata
// for each exported field. Used by the CLI to generate flags and by UIs to
// build configuration forms.
func StrategyParameters(s Strategy) []Parameter {
	v := reflect.ValueOf(s)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}

	paramType := v.Type()
	if paramType.Kind() != reflect.Struct {
		return nil
	}

	var params []Parameter

	for ii := 0; ii < paramType.NumField(); ii++ {
		field := paramType.Field(ii)
		if !field.IsExported() {
			continue
		}

		// Skip Strategy-typed fields -- these are children, not parameters.
		if field.Type.Implements(strategyType) ||
			(field.Type.Kind() == reflect.Pointer && field.Type.Elem().Implements(strategyType)) {
			continue
		}

		// Skip fields marked test-only -- they must not appear on any
		// user-facing surface.
		if IsTestOnlyField(field) {
			continue
		}

		name := ParameterName(field)

		var suggestions map[string]string
		if suggestTag := field.Tag.Get("suggest"); suggestTag != "" {
			suggestions = parseSuggestions(suggestTag)
		}

		minimum, maximum := ParameterRange(field)

		params = append(params, Parameter{
			Name:        name,
			FieldName:   field.Name,
			Description: field.Tag.Get("desc"),
			GoType:      field.Type,
			Default:     field.Tag.Get("default"),
			Suggestions: suggestions,
			Choices:     ParameterChoices(field),
			Min:         minimum,
			Max:         maximum,
		})
	}

	return params
}

// parseSuggestions parses a pipe-delimited suggest tag value into a map.
// Format: "Name1=value1|Name2=value2"
func parseSuggestions(tag string) map[string]string {
	paramMap := make(map[string]string)

	for _, entry := range strings.Split(tag, "|") {
		parts := strings.SplitN(entry, "=", 2)
		if len(parts) == 2 {
			paramMap[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}

	if len(paramMap) == 0 {
		return nil
	}

	return paramMap
}
