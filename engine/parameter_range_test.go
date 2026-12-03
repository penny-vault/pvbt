package engine_test

import (
	"reflect"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/penny-vault/pvbt/engine"
)

type rangeStrategy struct {
	typedParamBase
	Score  int     `pvbt:"score" default:"6" min:"0" max:"9"`
	Weight float64 `pvbt:"weight" default:"0.5" min:"0"`
	Free   int     `pvbt:"free"`
}

var _ = Describe("min and max tags", func() {
	var (
		strategy *rangeStrategy
		eng      *engine.Engine
	)

	BeforeEach(func() {
		strategy = &rangeStrategy{}
		eng = engine.New(strategy)
	})

	It("accepts values at the limits", func() {
		Expect(engine.ApplyParams(eng, "", map[string]string{"score": "0", "weight": "100"})).To(Succeed())
		Expect(strategy.Score).To(Equal(0))
		Expect(engine.ApplyParams(eng, "", map[string]string{"score": "9"})).To(Succeed())
		Expect(strategy.Score).To(Equal(9))
	})

	DescribeTable("rejects values outside the limits",
		func(name, value, message string) {
			err := engine.ApplyParams(eng, "", map[string]string{name: value})
			Expect(err).To(MatchError(And(ContainSubstring(name), ContainSubstring(message))))
		},
		Entry("above the maximum", "score", "10", "above the maximum of 9"),
		Entry("below the minimum", "weight", "-0.1", "below the minimum of 0"),
		Entry("not a number", "weight", "NaN", "not a number"),
	)

	It("reports the limits in the description, including a minimum of zero", func() {
		info := engine.DescribeStrategy(strategy)
		Expect(info.Parameters[0].Min).To(HaveValue(BeZero()))
		Expect(info.Parameters[0].Max).To(HaveValue(Equal(9.0)))
		Expect(info.Parameters[1].Max).To(BeNil())
		Expect(info.Parameters[2].Min).To(BeNil())
	})

	It("panics on invalid tags", func() {
		type invalid struct {
			Text     string `min:"1"`
			NotANum  int    `max:"many"`
			Reversed int    `min:"5" max:"1"`
			Default  int    `default:"12" max:"10"`
		}

		messages := []string{"requires an int or float64", "not a number", "above max", "invalid default"}
		for idx, message := range messages {
			field := reflect.TypeOf(invalid{}).Field(idx)
			Expect(func() { engine.ParameterRange(field) }).To(PanicWith(ContainSubstring(message)))
		}
	})
})
