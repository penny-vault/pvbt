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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("buildIntradayQuery", func() {
	start := time.Date(2026, 8, 3, 13, 30, 0, 0, time.UTC)
	end := start.Add(time.Hour)

	It("reads prices and volume as Float64 so Decimal columns can be scanned", func() {
		query, args := buildIntradayQuery("bars", intradayRequest{
			figis: []string{"BBG000B9XRY4"},
			start: start,
			end:   end,
		})

		Expect(query).To(Equal("SELECT composite_figi, event_date, toFloat64(open) AS open, " +
			"toFloat64(high) AS high, toFloat64(low) AS low, toFloat64(close) AS close, " +
			"toFloat64(volume) AS volume FROM bars " +
			"WHERE composite_figi IN ($1) AND event_date >= $2 AND event_date < $3 " +
			"ORDER BY composite_figi, event_date"))
		Expect(args).To(Equal([]any{[]string{"BBG000B9XRY4"}, start, end}))
	})

	It("filters on minutes since midnight when times of day are requested", func() {
		query, args := buildIntradayQuery("bars", intradayRequest{
			figis:      []string{"BBG000B9XRY4"},
			start:      start,
			end:        end,
			timesOfDay: []TimeOfDay{{Hour: 9, Minute: 31}, {Hour: 15, Minute: 59}},
		})

		Expect(query).To(ContainSubstring(" AND (toHour(event_date)*60 + toMinute(event_date)) IN ($4) ORDER BY"))
		Expect(args).To(HaveLen(4))
		Expect(args[3]).To(Equal([]int32{571, 959}))
	})
})
