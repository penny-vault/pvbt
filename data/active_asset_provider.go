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

package data

import (
	"context"
	"time"

	"github.com/penny-vault/pvbt/asset"
)

// ActiveAssetProvider is satisfied by any type that can return the set of
// assets that are active (listed and not yet delisted) as of a given date.
// It powers the active-assets universe, which tracks every tradeable
// instrument live on the simulation date rather than a curated index.
type ActiveAssetProvider interface {
	// ActiveAssets returns the assets active on t: those listed on or before
	// t and either never delisted or delisted after t. Assets with no listing
	// date are treated as listed from inception and included up to delisting.
	ActiveAssets(ctx context.Context, t time.Time) ([]asset.Asset, error)
}
