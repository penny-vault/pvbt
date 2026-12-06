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

package universe

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/data"
	"github.com/penny-vault/pvbt/portfolio"
)

// compile-time check
var _ Universe = (*activeUniverse)(nil)

// activeUniverse resolves membership to every asset active on the query date
// (listed and not yet delisted) via an ActiveAssetProvider, and caches results
// in memory keyed by Unix seconds.
type activeUniverse struct {
	provider data.ActiveAssetProvider
	ds       DataSource

	mu    sync.Mutex
	cache map[int64][]asset.Asset // keyed by Unix seconds
}

// NewActive creates an active-assets universe backed by the given provider. The
// universe has no data source until SetDataSource is called (or it is created
// via engine.ActiveUniverse()).
func NewActive(provider data.ActiveAssetProvider) *activeUniverse {
	return &activeUniverse{
		provider: provider,
		cache:    make(map[int64][]asset.Asset),
	}
}

// SetDataSource wires the universe to a data source.
func (u *activeUniverse) SetDataSource(ds DataSource) {
	u.ds = ds
}

// Assets returns the assets active at asOfDate, sorted by ticker. Results are
// cached. Errors from the provider are swallowed and nil is returned.
func (u *activeUniverse) Assets(asOfDate time.Time) []asset.Asset {
	u.mu.Lock()
	defer u.mu.Unlock()

	key := asOfDate.Unix()
	if members, ok := u.cache[key]; ok {
		return members
	}

	members, err := u.provider.ActiveAssets(context.Background(), asOfDate)
	if err != nil || len(members) == 0 {
		return nil
	}

	sort.Slice(members, func(i, j int) bool {
		return members[i].Ticker < members[j].Ticker
	})

	u.cache[key] = members

	return members
}

// Window returns a DataFrame covering [currentDate - lookback, currentDate]
// for the resolved assets and requested metrics.
func (u *activeUniverse) Window(ctx context.Context, lookback portfolio.Period, metrics ...data.Metric) (*data.DataFrame, error) {
	if u.ds == nil {
		return nil, fmt.Errorf("universe has no data source; was it created via engine.ActiveUniverse()?")
	}

	members := u.Assets(u.ds.CurrentDate())

	return u.ds.Fetch(ctx, members, lookback, metrics)
}

// At returns a single-row DataFrame at CurrentDate() for the resolved assets
// and requested metrics.
func (u *activeUniverse) At(ctx context.Context, metrics ...data.Metric) (*data.DataFrame, error) {
	if u.ds == nil {
		return nil, fmt.Errorf("universe has no data source; was it created via engine.ActiveUniverse()?")
	}

	now := u.ds.CurrentDate()
	members := u.Assets(now)

	return u.ds.FetchAt(ctx, members, now, metrics)
}

// CurrentDate returns the current simulation date from the data source, or
// zero time if no data source is set.
func (u *activeUniverse) CurrentDate() time.Time {
	if u.ds == nil {
		return time.Time{}
	}

	return u.ds.CurrentDate()
}
