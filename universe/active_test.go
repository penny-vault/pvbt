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

package universe_test

import (
	"context"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/data"
	"github.com/penny-vault/pvbt/portfolio"
	"github.com/penny-vault/pvbt/universe"
)

// mockActiveProvider returns assets keyed by t.Unix().
type mockActiveProvider struct {
	results map[int64][]asset.Asset
}

func (m *mockActiveProvider) ActiveAssets(_ context.Context, t time.Time) ([]asset.Asset, error) {
	if assets, ok := m.results[t.Unix()]; ok {
		return assets, nil
	}
	return nil, nil
}

// countingActiveProvider wraps mockActiveProvider and counts calls.
type countingActiveProvider struct {
	inner     *mockActiveProvider
	callCount *int
}

func (c *countingActiveProvider) ActiveAssets(ctx context.Context, t time.Time) ([]asset.Asset, error) {
	*c.callCount++
	return c.inner.ActiveAssets(ctx, t)
}

// errorActiveProvider always returns an error.
type errorActiveProvider struct{}

func (e *errorActiveProvider) ActiveAssets(_ context.Context, _ time.Time) ([]asset.Asset, error) {
	return nil, fmt.Errorf("provider error")
}

var _ = Describe("Active Universe", func() {
	var (
		aapl    asset.Asset
		goog    asset.Asset
		msft    asset.Asset
		now     time.Time
		emptyDF *data.DataFrame
	)

	BeforeEach(func() {
		aapl = asset.Asset{CompositeFigi: "FIGI-AAPL", Ticker: "AAPL"}
		goog = asset.Asset{CompositeFigi: "FIGI-GOOG", Ticker: "GOOG"}
		msft = asset.Asset{CompositeFigi: "FIGI-MSFT", Ticker: "MSFT"}
		now = time.Date(2025, 6, 15, 16, 0, 0, 0, time.UTC)
		emptyDF, _ = data.NewDataFrame(nil, nil, nil, data.Daily, nil)
	})

	Describe("Assets", func() {
		It("returns active assets from the provider sorted by ticker", func() {
			provider := &mockActiveProvider{
				results: map[int64][]asset.Asset{
					now.Unix(): {goog, aapl, msft},
				},
			}
			u := universe.NewActive(provider)
			assets := u.Assets(now)
			Expect(assets).To(HaveLen(3))
			Expect(assets[0].Ticker).To(Equal("AAPL"))
			Expect(assets[1].Ticker).To(Equal("GOOG"))
			Expect(assets[2].Ticker).To(Equal("MSFT"))
		})

		It("re-resolves membership as the date changes", func() {
			later := now.AddDate(0, 0, 1)
			provider := &mockActiveProvider{
				results: map[int64][]asset.Asset{
					now.Unix():   {aapl, goog},
					later.Unix(): {aapl, goog, msft},
				},
			}
			u := universe.NewActive(provider)
			Expect(u.Assets(now)).To(HaveLen(2))
			Expect(u.Assets(later)).To(HaveLen(3))
		})

		It("caches results for the same date", func() {
			callCount := 0
			provider := &countingActiveProvider{
				inner: &mockActiveProvider{
					results: map[int64][]asset.Asset{
						now.Unix(): {aapl, goog},
					},
				},
				callCount: &callCount,
			}
			u := universe.NewActive(provider)
			u.Assets(now)
			u.Assets(now)
			Expect(callCount).To(Equal(1))
		})

		It("returns nil when provider returns no assets", func() {
			provider := &mockActiveProvider{results: map[int64][]asset.Asset{}}
			u := universe.NewActive(provider)
			Expect(u.Assets(now)).To(BeNil())
		})

		It("returns nil when the provider returns an error", func() {
			u := universe.NewActive(&errorActiveProvider{})
			Expect(u.Assets(now)).To(BeNil())
		})
	})

	Describe("Window", func() {
		It("delegates to the data source with resolved assets", func() {
			provider := &mockActiveProvider{
				results: map[int64][]asset.Asset{
					now.Unix(): {aapl, goog},
				},
			}
			ds := &mockDataSource{currentDate: now, fetchResult: emptyDF}
			u := universe.NewActive(provider)
			u.SetDataSource(ds)

			result, err := u.Window(context.Background(), portfolio.Months(3), data.MetricClose)
			Expect(err).NotTo(HaveOccurred())
			Expect(ds.fetchCalled).To(BeTrue())
			Expect(ds.fetchAssets).To(ConsistOf(aapl, goog))
			Expect(ds.fetchPeriod).To(Equal(portfolio.Months(3)))
			Expect(result).To(BeIdenticalTo(emptyDF))
		})

		It("returns an error when no data source is set", func() {
			provider := &mockActiveProvider{results: map[int64][]asset.Asset{}}
			u := universe.NewActive(provider)
			_, err := u.Window(context.Background(), portfolio.Months(3), data.MetricClose)
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("At", func() {
		It("delegates to the data source with resolved assets", func() {
			provider := &mockActiveProvider{
				results: map[int64][]asset.Asset{
					now.Unix(): {aapl},
				},
			}
			ds := &mockDataSource{currentDate: now, fetchResult: emptyDF}
			u := universe.NewActive(provider)
			u.SetDataSource(ds)

			result, err := u.At(context.Background(), data.MetricClose)
			Expect(err).NotTo(HaveOccurred())
			Expect(ds.fetchCalled).To(BeTrue())
			Expect(ds.fetchAssets).To(ConsistOf(aapl))
			Expect(result).To(BeIdenticalTo(emptyDF))
		})

		It("returns an error when no data source is set", func() {
			provider := &mockActiveProvider{results: map[int64][]asset.Asset{}}
			u := universe.NewActive(provider)
			_, err := u.At(context.Background(), data.MetricClose)
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("CurrentDate", func() {
		It("delegates to the data source", func() {
			provider := &mockActiveProvider{results: map[int64][]asset.Asset{}}
			ds := &mockDataSource{currentDate: now}
			u := universe.NewActive(provider)
			u.SetDataSource(ds)

			Expect(u.CurrentDate()).To(Equal(now))
		})

		It("returns zero time when no data source is set", func() {
			provider := &mockActiveProvider{results: map[int64][]asset.Asset{}}
			u := universe.NewActive(provider)
			Expect(u.CurrentDate()).To(Equal(time.Time{}))
		})
	})
})
