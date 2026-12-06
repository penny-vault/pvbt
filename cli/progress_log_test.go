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

package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/penny-vault/pvbt/engine"
	"github.com/rs/zerolog"
)

var _ = Describe("progressLogger", func() {
	var (
		buf      *bytes.Buffer
		clock    time.Time
		plog     *progressLogger
		runStart time.Time
		runEnd   time.Time
	)

	// event returns the progress event for the given step of a 100-step run
	// spread evenly over 100 days.
	event := func(step int) engine.ProgressEvent {
		return engine.ProgressEvent{
			Step:       step,
			TotalSteps: 100,
			Date:       runStart.AddDate(0, 0, step),
			Start:      runStart,
			End:        runEnd,
		}
	}

	lines := func() []map[string]any {
		var out []map[string]any

		for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			if line == "" {
				continue
			}

			var rec map[string]any
			Expect(json.Unmarshal([]byte(line), &rec)).To(Succeed())
			out = append(out, rec)
		}

		return out
	}

	BeforeEach(func() {
		buf = &bytes.Buffer{}
		clock = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		runStart = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		runEnd = runStart.AddDate(0, 0, 100)
		plog = newProgressLogger(zerolog.New(buf), func() time.Time { return clock })
	})

	It("logs once per 5% of the run when steps are fast", func() {
		for step := 1; step <= 100; step++ {
			clock = clock.Add(time.Second)
			plog.Progress(event(step))
		}

		recs := lines()
		Expect(recs).To(HaveLen(20))
		Expect(recs[0]["pct"]).To(BeNumerically("==", 5))
		Expect(recs[0]["date"]).To(Equal("2020-01-06"))
		Expect(recs[0]["step"]).To(BeNumerically("==", 5))
		Expect(recs[0]["total_steps"]).To(BeNumerically("==", 100))
		Expect(recs[0]["elapsed"]).To(Equal("5s"))
		Expect(recs[0]["eta"]).To(Equal("1m35s"))
		Expect(recs[0]["message"]).To(Equal("backtest progress"))
		Expect(recs[19]["pct"]).To(BeNumerically("==", 100))
	})

	It("logs at least once a minute when steps are slow", func() {
		for step := 1; step <= 3; step++ {
			clock = clock.Add(40 * time.Second)
			plog.Progress(event(step))
		}

		recs := lines()
		Expect(recs).To(HaveLen(1))
		Expect(recs[0]["step"]).To(BeNumerically("==", 2))
	})

	It("always logs the final step", func() {
		clock = clock.Add(time.Second)
		plog.Progress(event(100))
		clock = clock.Add(time.Second)
		plog.Progress(event(100))

		Expect(lines()).To(HaveLen(2))
	})
})
