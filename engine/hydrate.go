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
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/universe"
)

var (
	assetType    = reflect.TypeOf(asset.Asset{})
	universeType = reflect.TypeOf((*universe.Universe)(nil)).Elem()
	durationType = reflect.TypeOf(time.Duration(0))
	strategyType = reflect.TypeOf((*Strategy)(nil)).Elem()
)

// hydrateTextParameter applies the `default` tag to a text parameter the
// caller has not set, then resolves any tickers the value holds.
func hydrateTextParameter(eng *Engine, field reflect.StructField, fieldValue reflect.Value) error {
	if !fieldValue.CanSet() {
		return nil
	}

	defaultVal := field.Tag.Get("default")
	if defaultVal != "" && fieldValue.IsZero() && !eng.IsUserParam(ParameterName(field)) {
		if err := SetTextParameter(field, fieldValue, defaultVal); err != nil {
			return fmt.Errorf("parsing default %q: %w", defaultVal, err)
		}
	}

	resolver, ok := fieldValue.Addr().Interface().(AssetResolver)
	if !ok {
		return nil
	}

	var lookupErr error

	err := resolver.ResolveAssets(func(ticker string) asset.Asset {
		resolved, err := eng.resolveParamAsset(ticker)
		if err != nil && lookupErr == nil {
			lookupErr = err
		}

		return resolved
	})
	if lookupErr != nil {
		err = lookupErr
	}

	if err != nil {
		return fmt.Errorf("resolving assets: %w", err)
	}

	return nil
}

// hydrateFields reflects over the target struct and populates exported fields
// from their `default` tags. Fields whose names appear in eng.userParams
// (set by ApplyParams or engine.WithUserParams) are skipped entirely so an
// explicit zero override is preserved. Other non-zero fields are also left
// alone. asset.Asset fields are resolved via the engine's asset registry.
// universe.Universe fields are built from comma-separated tickers via
// e.Universe. Text parameters parse themselves; see IsTextParameter.
func hydrateFields(eng *Engine, target interface{}) error {
	val := reflect.ValueOf(target)
	if val.Kind() == reflect.Pointer {
		val = val.Elem()
	}

	targetType := val.Type()
	if targetType.Kind() != reflect.Struct {
		return nil
	}

	for ii := 0; ii < targetType.NumField(); ii++ {
		field := targetType.Field(ii)
		if !field.IsExported() {
			continue
		}

		// Skip Strategy-typed fields -- handled by discoverChildren.
		if field.Type.Implements(strategyType) ||
			(field.Type.Kind() == reflect.Pointer && field.Type.Elem().Implements(strategyType)) {
			continue
		}

		// These panic if the choices, min, or max tag is invalid or excludes
		// the default.
		ParameterChoices(field)
		ParameterRange(field)

		if IsTextParameter(field) {
			if err := hydrateTextParameter(eng, field, val.Field(ii)); err != nil {
				return fmt.Errorf("hydrate %s.%s: %w", targetType.Name(), field.Name, err)
			}

			continue
		}

		defaultVal := field.Tag.Get("default")
		paramName := ParameterName(field)

		// Without a default, only a value the user supplied needs resolving.
		if defaultVal == "" && !eng.IsUserParam(paramName) {
			continue
		}

		fieldValue := val.Field(ii)
		if !fieldValue.CanSet() {
			continue
		}

		// For asset.Asset fields that were pre-set (e.g. by CLI flags) with
		// only a Ticker, re-resolve through the asset registry so downstream
		// code has the full metadata (CompositeFigi, exchange, etc.).
		if field.Type == assetType && !fieldValue.IsZero() {
			existing := fieldValue.Interface().(asset.Asset)
			if existing.CompositeFigi == "" && existing.Ticker != "" {
				resolved, err := eng.resolveParamAsset(existing.Ticker)
				if err != nil {
					return fmt.Errorf("hydrate %s.%s: %w", targetType.Name(), field.Name, err)
				}

				fieldValue.Set(reflect.ValueOf(resolved))
			}

			continue
		}

		// For universe fields that were pre-set (e.g. by CLI flags), re-wire
		// with the engine's data source so data fetching works.
		if field.Type.Implements(universeType) && !fieldValue.IsZero() {
			existing := fieldValue.Interface().(universe.Universe)

			// User-supplied tickers are always a static universe. Any other
			// kind was built by the strategy, so leave it alone.
			if _, isStatic := existing.(*universe.StaticUniverse); defaultVal == "" && !isStatic {
				continue
			}

			existingAssets := existing.Assets(time.Time{})

			assets := make([]asset.Asset, len(existingAssets))
			for idx, member := range existingAssets {
				resolved, err := eng.resolveParamAsset(member.Ticker)
				if err != nil {
					return fmt.Errorf("hydrate %s.%s: %w", targetType.Name(), field.Name, err)
				}

				assets[idx] = resolved
			}

			fieldValue.Set(reflect.ValueOf(eng.Universe(assets...)))

			continue
		}

		// Skip fields with no default to apply, and non-zero fields (caller
		// may have pre-set them).
		if defaultVal == "" || !fieldValue.IsZero() {
			continue
		}

		// Skip fields the caller explicitly applied, even if their value
		// is the Go zero (e.g. --sector-cap 0 or a preset that sets it
		// to zero). Without this check, the "is zero" branch below would
		// silently overwrite the explicit zero with the struct-tag
		// default. An empty asset or universe is not a usable value, so
		// those still take their default.
		isAssetField := field.Type == assetType || field.Type.Implements(universeType)
		if !isAssetField && eng.IsUserParam(paramName) {
			continue
		}

		switch {
		case field.Type == assetType:
			resolved, err := eng.resolveParamAsset(defaultVal)
			if err != nil {
				return fmt.Errorf("hydrate %s.%s: %w", targetType.Name(), field.Name, err)
			}

			fieldValue.Set(reflect.ValueOf(resolved))

		case field.Type.Implements(universeType):
			tickers := strings.Split(defaultVal, ",")

			assets := make([]asset.Asset, len(tickers))
			for tickerIdx, ticker := range tickers {
				resolved, err := eng.resolveParamAsset(strings.TrimSpace(ticker))
				if err != nil {
					return fmt.Errorf("hydrate %s.%s: %w", targetType.Name(), field.Name, err)
				}

				assets[tickerIdx] = resolved
			}

			u := eng.Universe(assets...)
			fieldValue.Set(reflect.ValueOf(u))

		case field.Type == durationType:
			d, err := time.ParseDuration(defaultVal)
			if err != nil {
				return fmt.Errorf("hydrate %s.%s: parsing duration %q: %w", targetType.Name(), field.Name, defaultVal, err)
			}

			fieldValue.Set(reflect.ValueOf(d))

		default:
			switch field.Type.Kind() {
			case reflect.Float64:
				f, err := strconv.ParseFloat(defaultVal, 64)
				if err != nil {
					return fmt.Errorf("hydrate %s.%s: parsing float64 %q: %w", targetType.Name(), field.Name, defaultVal, err)
				}

				fieldValue.SetFloat(f)
			case reflect.Int:
				n, err := strconv.Atoi(defaultVal)
				if err != nil {
					return fmt.Errorf("hydrate %s.%s: parsing int %q: %w", targetType.Name(), field.Name, defaultVal, err)
				}

				fieldValue.SetInt(int64(n))
			case reflect.String:
				fieldValue.SetString(defaultVal)
			case reflect.Bool:
				b, err := strconv.ParseBool(defaultVal)
				if err != nil {
					return fmt.Errorf("hydrate %s.%s: parsing bool %q: %w", targetType.Name(), field.Name, defaultVal, err)
				}

				fieldValue.SetBool(b)
			}
		}
	}

	return nil
}
