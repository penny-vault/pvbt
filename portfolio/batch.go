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

package portfolio

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/broker"
	"github.com/penny-vault/pvbt/data"
)

// OrderGroupSpec describes an order group before submission.
type OrderGroupSpec struct {
	GroupID    string
	Type       broker.GroupType
	EntryIndex int // index into batch.Orders; -1 for standalone OCO
	StopLoss   ExitTarget
	TakeProfit ExitTarget
}

// Batch accumulates orders and annotations produced during a single engine
// frame. Rather than executing trades immediately, a Batch buffers them so
// that middleware layers can inspect or modify the full set before any order
// reaches the broker. Account.ExecuteBatch drains the batch through the
// middleware chain and submits the final orders.
type Batch struct {
	// Timestamp is the frame's trading date.
	Timestamp time.Time

	// Orders holds orders accumulated by calls to Order and RebalanceTo.
	Orders []broker.Order

	// Annotations holds key-value metadata accumulated by calls to Annotate.
	Annotations map[string]string

	// Outcomes records how each submitted order resolved -- filled or
	// failed. Account.ExecuteBatch appends to it as the broker's fills
	// drain. A strategy's Reconcile reads it (via Outcomes / FailedOrders)
	// to react to orders the market did not fill.
	Outcomes []OrderOutcome

	// batchID is the Account-assigned identifier for this batch, set on the
	// first ExecuteBatch pass and reused across reconcile passes.
	batchID int

	// executed counts the orders already submitted by ExecuteBatch. A later
	// pass (after Reconcile appends follow-up orders) submits only
	// Orders[executed:], and the projected-state helpers replay only those
	// unexecuted orders so already-filled orders are not counted twice.
	executed int

	// executedGroups counts the order groups already submitted, mirroring
	// executed for grouped (bracket/OCO) orders.
	executedGroups int

	// SkipMiddleware bypasses the middleware chain when true. Used for
	// margin-call response batches where risk limits must not block
	// emergency position adjustments.
	SkipMiddleware bool

	// portfolio is the read-only portfolio snapshot used for price and
	// position queries. It is unexported to prevent strategy code from
	// modifying it through the Batch.
	portfolio Portfolio

	// groups holds order group specifications accumulated during Order calls.
	groups []OrderGroupSpec

	// targetOps records, in call order, the target-weight changes requested
	// through RebalanceTo, Allocate and Liquidate. Account.ExecuteBatch
	// applies them to the previous batch's target book to produce this
	// batch's book.
	targetOps []targetOp

	// targetOpsApplied counts the targetOps already applied by ExecuteBatch,
	// so a reconcile pass applies only the operations added since.
	targetOpsApplied int
}

// targetOpKind identifies how a targetOp changes the target book.
type targetOpKind int

const (
	// targetReplace replaces the whole book with members (RebalanceTo).
	targetReplace targetOpKind = iota
	// targetSet sets one asset's weight and keeps the rest (Allocate).
	targetSet
	// targetRemove drops one asset from the book (Liquidate).
	targetRemove
)

// targetOp is a single change to the strategy's target book.
type targetOp struct {
	kind    targetOpKind
	members map[asset.Asset]float64
	asset   asset.Asset
	weight  float64
}

// applyTargetOps applies ops to a copy of book and returns the result. The
// returned map is never nil, so a book emptied by the operations (an
// all-cash target) stays distinguishable from a batch that set no targets.
// Zero weights are dropped: an asset targeted at zero is not in the book.
func applyTargetOps(book map[asset.Asset]float64, ops []targetOp) map[asset.Asset]float64 {
	result := make(map[asset.Asset]float64, len(book))
	for ast, weight := range book {
		result[ast] = weight
	}

	for _, op := range ops {
		switch op.kind {
		case targetReplace:
			clear(result)

			for ast, weight := range op.members {
				if weight != 0 {
					result[ast] = weight
				}
			}
		case targetSet:
			if op.weight == 0 {
				delete(result, op.asset)
			} else {
				result[op.asset] = op.weight
			}
		case targetRemove:
			delete(result, op.asset)
		}
	}

	return result
}

// NewBatch creates an empty Batch for the given timestamp and portfolio snapshot.
func NewBatch(timestamp time.Time, port Portfolio) *Batch {
	return &Batch{
		Timestamp:   timestamp,
		Orders:      nil,
		Annotations: make(map[string]string),
		portfolio:   port,
	}
}

// OrderOutcome reports how a single submitted order resolved. A filled order
// has Filled true with the executed Qty and Price; a failed order has Filled
// false and Err describing why it did not execute (no price available, a risk
// or margin rejection, or -- for limit orders -- a price that was never
// touched).
type OrderOutcome struct {
	Order  broker.Order
	Filled bool
	Qty    float64
	Price  float64
	Err    error
}

// FailedOrders returns the outcomes of orders that did not fill. A strategy's
// Reconcile uses it to decide whether to amend the batch (e.g. resubmit a
// failed order as a market order) before the batch settles.
func (b *Batch) FailedOrders() []OrderOutcome {
	failed := make([]OrderOutcome, 0, len(b.Outcomes))

	for _, outcome := range b.Outcomes {
		if !outcome.Filled {
			failed = append(failed, outcome)
		}
	}

	return failed
}

// Portfolio returns the read-only portfolio reference associated with this batch.
func (b *Batch) Portfolio() Portfolio {
	return b.portfolio
}

// unexecutedOrders returns the orders appended since the last ExecuteBatch
// pass -- the ones a subsequent pass still needs to submit. The projected-state
// helpers replay only these so orders already filled (and thus already
// reflected in the portfolio) are not counted a second time.
func (b *Batch) unexecutedOrders() []broker.Order {
	return b.Orders[b.executed:]
}

// Groups returns the order group specifications accumulated during Order calls.
func (b *Batch) Groups() []OrderGroupSpec {
	return b.groups
}

// Annotate stores a key-value pair in the batch's annotation map.
// Calling Annotate again with the same key overwrites the previous value.
func (b *Batch) Annotate(key, value string) {
	b.Annotations[key] = value
}

// Order accumulates a broker.Order in the batch without executing it.
// The side, asset, and quantity are recorded along with any modifiers
// (Limit, Stop, time-in-force, WithJustification, etc.).
func (b *Batch) Order(_ context.Context, ast asset.Asset, side Side, qty float64, mods ...OrderModifier) error {
	order := broker.Order{
		Asset:       ast,
		Qty:         qty,
		OrderType:   broker.Market,
		TimeInForce: broker.Day,
	}

	switch side {
	case Buy:
		order.Side = broker.Buy
	case Sell:
		order.Side = broker.Sell
	}

	bracket, oco := applyOrderModifiers(&order, mods)

	groupIndex := len(b.groups)
	ts := b.Timestamp.UnixNano()

	if oco != nil {
		// Discard the original order. Create two broker.Order entries from the OCO legs.
		groupID := fmt.Sprintf("oco-%d-%d", ts, groupIndex)

		legAOrder := broker.Order{
			Asset:       ast,
			Side:        order.Side,
			Qty:         qty,
			TimeInForce: order.TimeInForce,
			GTDDate:     order.GTDDate,
			GroupID:     groupID,
			GroupRole:   broker.RoleStopLoss,
			OrderType:   oco.legA.OrderType,
		}
		if oco.legA.OrderType == broker.Stop {
			legAOrder.StopPrice = oco.legA.Price
		} else {
			legAOrder.LimitPrice = oco.legA.Price
		}

		legBOrder := broker.Order{
			Asset:       ast,
			Side:        order.Side,
			Qty:         qty,
			TimeInForce: order.TimeInForce,
			GTDDate:     order.GTDDate,
			GroupID:     groupID,
			GroupRole:   broker.RoleTakeProfit,
			OrderType:   oco.legB.OrderType,
		}
		if oco.legB.OrderType == broker.Stop {
			legBOrder.StopPrice = oco.legB.Price
		} else {
			legBOrder.LimitPrice = oco.legB.Price
		}

		b.Orders = append(b.Orders, legAOrder, legBOrder)
		b.groups = append(b.groups, OrderGroupSpec{
			GroupID:    groupID,
			Type:       broker.GroupOCO,
			EntryIndex: -1,
		})

		return nil
	}

	if bracket != nil {
		// Tag the entry order with GroupID and GroupRole=RoleEntry.
		groupID := fmt.Sprintf("bracket-%d-%d", ts, groupIndex)
		entryIndex := len(b.Orders)

		order.GroupID = groupID
		order.GroupRole = broker.RoleEntry

		b.Orders = append(b.Orders, order)
		b.groups = append(b.groups, OrderGroupSpec{
			GroupID:    groupID,
			Type:       broker.GroupBracket,
			EntryIndex: entryIndex,
			StopLoss:   bracket.stopLoss,
			TakeProfit: bracket.takeProfit,
		})

		return nil
	}

	b.Orders = append(b.Orders, order)

	return nil
}

// applyOrderModifiers applies the order modifiers to order, setting limit and
// stop prices, time-in-force, justification, and lot selection, and inferring
// the order type from the presence of limit/stop prices. Bracket and OCO
// modifiers are not applied to the order directly; they are returned so the
// caller can perform the group expansion. Either return value is nil when the
// corresponding modifier is absent.
func applyOrderModifiers(order *broker.Order, mods []OrderModifier) (*bracketModifier, *ocoModifier) {
	var hasLimit, hasStop bool

	var bracket *bracketModifier

	var oco *ocoModifier

	for _, mod := range mods {
		switch modifier := mod.(type) {
		case limitModifier:
			order.LimitPrice = modifier.price
			hasLimit = true
		case stopModifier:
			order.StopPrice = modifier.price
			hasStop = true
		case dayOrderModifier:
			order.TimeInForce = broker.Day
		case goodTilCancelModifier:
			order.TimeInForce = broker.GTC
		case fillOrKillModifier:
			order.TimeInForce = broker.FOK
		case immediateOrCancelModifier:
			order.TimeInForce = broker.IOC
		case onTheOpenModifier:
			order.TimeInForce = broker.OnOpen
		case onTheCloseModifier:
			order.TimeInForce = broker.OnClose
		case goodTilDateModifier:
			order.TimeInForce = broker.GTD
			order.GTDDate = modifier.date
		case justificationModifier:
			order.Justification = modifier.reason
		case lotSelectionModifier:
			order.LotSelection = int(modifier.method)
		case bracketModifier:
			captured := modifier
			bracket = &captured
		case ocoModifier:
			captured := modifier
			oco = &captured
		}
	}

	if hasLimit && hasStop {
		order.OrderType = broker.StopLimit
	} else if hasLimit {
		order.OrderType = broker.Limit
	} else if hasStop {
		order.OrderType = broker.Stop
	}

	return bracket, oco
}

// Allocate appends a single order that drives the named asset toward the
// target weight of the portfolio's projected value, leaving every other
// position untouched. It is the incremental, single-name analogue of
// RebalanceTo (which replaces the entire book and liquidates any held name
// absent from the allocation). The order is sized off ProjectedValue and the
// asset's projected position value at the time of the call; during an
// intra-day firing those reflect the live eng.Now() marks, so the resulting
// position value is approximately weight * portfolio value once the order
// fills at the next bar. A negative weight opens or extends a short position.
// Allocate is a no-op when the position is already at the target. Bracket and
// OCO modifiers are not supported. Either way, the batch's target book sets
// the asset to weight and keeps every other target (see
// Account.TargetWeights).
func (b *Batch) Allocate(_ context.Context, ast asset.Asset, weight float64, mods ...OrderModifier) error {
	targetDollars := weight * b.ProjectedValue()
	diff := targetDollars - b.projectedPositionValue(ast)

	if diff == 0 {
		b.recordTarget(targetOp{kind: targetSet, asset: ast, weight: weight})

		return nil
	}

	order := broker.Order{
		Asset:       ast,
		Amount:      math.Abs(diff),
		OrderType:   broker.Market,
		TimeInForce: broker.Day,
		Side:        broker.Buy,
	}

	if diff < 0 {
		order.Side = broker.Sell
	}

	bracket, oco := applyOrderModifiers(&order, mods)
	if bracket != nil || oco != nil {
		return fmt.Errorf("portfolio: Allocate does not support bracket or OCO modifiers")
	}

	b.recordTarget(targetOp{kind: targetSet, asset: ast, weight: weight})
	b.Orders = append(b.Orders, order)

	return nil
}

// recordTarget appends op to the batch's target-weight history. Operations on
// $CASH are ignored: cash is the remainder of the book, not a member of it.
func (b *Batch) recordTarget(op targetOp) {
	if op.kind != targetReplace && op.asset.Ticker == "$CASH" {
		return
	}

	b.targetOps = append(b.targetOps, op)
}

// Liquidate appends a single order that closes the named asset's projected
// position, leaving every other position untouched. A long position is sold
// and a short position is covered. It is a no-op when the projected position
// is flat. Bracket and OCO modifiers are not supported. Either way, the asset
// is removed from the batch's target book (see Account.TargetWeights).
func (b *Batch) Liquidate(_ context.Context, ast asset.Asset, mods ...OrderModifier) error {
	qty := b.ProjectedHoldings()[ast]
	if qty == 0 {
		b.recordTarget(targetOp{kind: targetRemove, asset: ast})

		return nil
	}

	order := broker.Order{
		Asset:       ast,
		Qty:         math.Abs(qty),
		OrderType:   broker.Market,
		TimeInForce: broker.Day,
		Side:        broker.Sell,
	}

	if qty < 0 {
		order.Side = broker.Buy
	}

	bracket, oco := applyOrderModifiers(&order, mods)
	if bracket != nil || oco != nil {
		return fmt.Errorf("portfolio: Liquidate does not support bracket or OCO modifiers")
	}

	b.recordTarget(targetOp{kind: targetRemove, asset: ast})
	b.Orders = append(b.Orders, order)

	return nil
}

// RebalanceTo computes the orders needed to move from the current portfolio
// state to the target allocations and appends them to batch.Orders. It
// mirrors Account.RebalanceTo but uses projectedPositionValue / ProjectedValue
// so that earlier orders in the batch are taken into account when computing
// buy/sell amounts. Each allocation replaces the batch's target book with its
// members, even when no orders are needed (see Account.TargetWeights).
func (b *Batch) RebalanceTo(_ context.Context, allocs ...Allocation) error {
	for _, alloc := range allocs {
		// Filter out $CASH entries -- cash is the implicit remainder.
		filtered := make(map[asset.Asset]float64, len(alloc.Members))
		for memberAsset, weight := range alloc.Members {
			if memberAsset.Ticker != "$CASH" {
				filtered[memberAsset] = weight
			}
		}

		alloc = Allocation{
			Date:          alloc.Date,
			Members:       filtered,
			Justification: alloc.Justification,
		}

		b.recordTarget(targetOp{kind: targetReplace, members: filtered})

		totalValue := b.ProjectedValue()

		type pendingOrder struct {
			asset  asset.Asset
			side   Side
			qty    float64 // share count for full liquidations
			amount float64 // dollar amount for partial adjustments
		}

		var sells []pendingOrder

		var coverBuys []pendingOrder

		// Liquidate all positions not in the target allocation.
		// Long positions are sold; short positions are covered (bought back).
		// Projected holdings (not actual) so positions already sold by
		// earlier orders in this batch are not sold a second time.
		// Project holdings once per phase: recomputing them for every member
		// makes a rebalance quadratic in the number of positions.
		holdings := b.ProjectedHoldings()

		for ast, qty := range holdings {
			if _, ok := alloc.Members[ast]; !ok && qty != 0 {
				if qty > 0 {
					sells = append(sells, pendingOrder{asset: ast, side: Sell, qty: qty})
				} else {
					coverBuys = append(coverBuys, pendingOrder{asset: ast, side: Buy, qty: math.Abs(qty)})
				}
			}
		}

		// Sell overweight positions.
		for ast, weight := range alloc.Members {
			targetDollars := weight * totalValue
			currentDollars := b.positionValueIn(holdings, ast)
			diff := targetDollars - currentDollars

			if diff < 0 {
				sells = append(sells, pendingOrder{asset: ast, side: Sell, amount: -diff})
			}
		}

		for _, sell := range sells {
			order := broker.Order{
				Asset:         sell.asset,
				Side:          broker.Sell,
				Qty:           sell.qty,
				Amount:        sell.amount,
				OrderType:     broker.Market,
				TimeInForce:   broker.Day,
				Justification: alloc.Justification,
			}
			b.Orders = append(b.Orders, order)
		}

		// Cover short positions not in the target allocation.
		for _, cover := range coverBuys {
			order := broker.Order{
				Asset:         cover.asset,
				Side:          broker.Buy,
				Qty:           cover.qty,
				OrderType:     broker.Market,
				TimeInForce:   broker.Day,
				Justification: alloc.Justification,
			}
			b.Orders = append(b.Orders, order)
		}

		// Recompute value after projected sells/covers to use actual available cash.
		postSellValue := b.ProjectedValue()
		postSellHoldings := b.ProjectedHoldings()

		var buys []pendingOrder

		for ast, weight := range alloc.Members {
			targetDollars := weight * postSellValue
			currentDollars := b.positionValueIn(postSellHoldings, ast)
			diff := targetDollars - currentDollars

			if diff > 0 {
				buys = append(buys, pendingOrder{asset: ast, side: Buy, amount: diff})
			}
		}

		// Sells are rounded down to whole shares, so each can leave a little
		// more held than its target. Buys sized from the targets alone would
		// then push long exposure past what the allocation asks for, and a
		// broker enforcing a leverage cap rejects whichever buy lands last.
		// Budget the buys to the target long value instead and scale them
		// down together when they would exceed it.
		totalBuys := 0.0
		for _, buy := range buys {
			totalBuys += buy.amount
		}

		if budget := b.longBuyBudget(alloc.Members, postSellValue, postSellHoldings); totalBuys > budget {
			factor := math.Max(budget, 0) / totalBuys
			for i := range buys {
				buys[i].amount *= factor
			}
		}

		for _, buy := range buys {
			if buy.amount <= 0 {
				continue
			}

			order := broker.Order{
				Asset:         buy.asset,
				Side:          broker.Buy,
				Amount:        buy.amount,
				OrderType:     broker.Market,
				TimeInForce:   broker.Day,
				Justification: alloc.Justification,
			}
			b.Orders = append(b.Orders, order)
		}
	}

	return nil
}

// longBuyBudget returns how much a rebalance may buy: the allocation's target
// long value less the long value projected after the batch's orders so far,
// plus what it takes to cover any short in an asset the allocation wants long.
func (b *Batch) longBuyBudget(members map[asset.Asset]float64, value float64, holdings map[asset.Asset]float64) float64 {
	target := 0.0

	for ast, weight := range members {
		if weight > 0 {
			target += weight * value
			target += math.Max(-b.positionValueIn(holdings, ast), 0)
		}
	}

	current := 0.0

	for ast, qty := range holdings {
		if price := b.priceOf(ast); qty > 0 && price > 0 {
			current += qty * price
		}
	}

	return target - current
}

// ProjectedHoldings returns what holdings would be if all batch orders
// executed at last known prices. Dollar-amount orders are converted to share
// quantities using math.Floor(amount / price). Assets with unknown prices
// (priceOf returns 0) that only appear in buy orders are not added to the
// projected holdings.
//
// When active substitutions exist (the portfolio implements TaxAware),
// order assets that are substitutes for a logical original are recorded
// under the original asset name, consistent with the logical view
// returned by Holdings().
func (b *Batch) ProjectedHoldings() map[asset.Asset]float64 {
	holdings := make(map[asset.Asset]float64)

	// Seed with current holdings (already mapped to logical by Account.Holdings).
	for ast, qty := range b.portfolio.Holdings() {
		holdings[ast] = qty
	}

	// Obtain active substitutions if the portfolio supports them.
	var subs map[asset.Asset]Substitution

	if taxAware, ok := b.portfolio.(TaxAware); ok {
		subs = taxAware.ActiveSubstitutions()
	}

	for _, order := range b.unexecutedOrders() {
		price := b.priceOf(order.Asset)

		var qty float64

		if order.Qty != 0 {
			qty = order.Qty
		} else if price > 0 && order.Amount > 0 {
			qty = math.Floor(order.Amount / price)
		}

		// Map the order asset to its logical original if a substitution is active.
		orderAsset := order.Asset
		if len(subs) > 0 {
			orderAsset = mapToLogical(order.Asset, subs, b.Timestamp)
		}

		switch order.Side {
		case broker.Buy:
			holdings[orderAsset] += qty
		case broker.Sell:
			holdings[orderAsset] -= qty
		}

		if holdings[orderAsset] == 0 {
			delete(holdings, orderAsset)
		}
	}

	return holdings
}

// ProjectedValue returns the total portfolio value after all batch orders
// execute at last known prices.
func (b *Batch) ProjectedValue() float64 {
	total := b.projectedCash()

	for ast, qty := range b.ProjectedHoldings() {
		price := b.priceOf(ast)
		if price > 0 {
			total += qty * price
		}
	}

	total += b.pendingUnpricedValue()

	return total
}

// pendingUnpricedValue sums the value of pending dollar-amount orders for
// assets that have no derivable price (not currently held and absent from the
// price frame) and therefore never appear in ProjectedHoldings. A $X buy of
// such an asset creates a position worth $X once it fills. Without this term
// the cash those orders consume would vanish from projected value, so
// successive Allocate calls in one batch -- e.g. new entries opened during an
// intraday firing on an all-cash account -- would each size against a
// shrinking base and compound their under-sizing.
func (b *Batch) pendingUnpricedValue() float64 {
	seen := make(map[asset.Asset]bool)

	var total float64

	for _, order := range b.unexecutedOrders() {
		ast := order.Asset
		if seen[ast] {
			continue
		}

		seen[ast] = true

		if b.priceOf(ast) > 0 {
			continue
		}

		total += b.pendingDollarFlow(ast)
	}

	return total
}

// pendingDollarFlow returns the net dollar amount of pending dollar-amount
// (Amount-based) orders for ast: buy orders add and sell orders subtract.
// Quantity-based orders are excluded because they cannot be valued without a
// price, which an unpriced asset by definition lacks.
func (b *Batch) pendingDollarFlow(ast asset.Asset) float64 {
	var flow float64

	for _, order := range b.unexecutedOrders() {
		if order.Asset != ast || order.Amount <= 0 {
			continue
		}

		switch order.Side {
		case broker.Buy:
			flow += order.Amount
		case broker.Sell:
			flow -= order.Amount
		}
	}

	return flow
}

// ProjectedWeights returns position weights after projected execution.
// Each weight is the position's dollar value divided by total projected value.
// Returns an empty map if projected value is zero.
func (b *Batch) ProjectedWeights() map[asset.Asset]float64 {
	total := b.ProjectedValue()
	if total == 0 {
		return make(map[asset.Asset]float64)
	}

	holdings := b.ProjectedHoldings()
	weights := make(map[asset.Asset]float64, len(holdings))

	for ast, qty := range holdings {
		price := b.priceOf(ast)
		if price > 0 {
			weights[ast] = (qty * price) / total
		}
	}

	return weights
}

// projectedPositionValue returns the dollar value of an asset's position
// in the projected state (after applying all batch orders so far). For an
// asset with no derivable price (not held, absent from the price frame), the
// position is valued from its pending dollar-amount orders, since those orders
// cannot be expressed as a share count and so do not appear in ProjectedHoldings.
func (b *Batch) projectedPositionValue(ast asset.Asset) float64 {
	return b.positionValueIn(b.ProjectedHoldings(), ast)
}

// positionValueIn is projectedPositionValue against holdings the caller has
// already projected, so loops over many assets project only once.
func (b *Batch) positionValueIn(holdings map[asset.Asset]float64, ast asset.Asset) float64 {
	price := b.priceOf(ast)
	if price <= 0 {
		return b.pendingDollarFlow(ast)
	}

	return holdings[ast] * price
}

// projectedCash returns the cash balance after all batch orders execute.
// Sell orders (by qty or dollar amount) add cash; buy orders subtract cash.
// A dollar-amount order moves the value of the whole shares it buys or
// sells, matching ProjectedHoldings, so projected cash and holdings stay
// consistent.
func (b *Batch) projectedCash() float64 {
	cash := b.portfolio.Cash()

	for _, order := range b.unexecutedOrders() {
		price := b.priceOf(order.Asset)

		var dollarAmount float64

		switch {
		case order.Amount > 0 && price > 0:
			dollarAmount = math.Floor(order.Amount/price) * price
		case order.Amount > 0:
			dollarAmount = order.Amount
		case order.Qty != 0 && price > 0:
			dollarAmount = order.Qty * price
		}

		switch order.Side {
		case broker.Buy:
			cash -= dollarAmount
		case broker.Sell:
			cash += dollarAmount
		}
	}

	return cash
}

// priceOf derives the per-share price for an asset. For held assets the price
// is computed from PositionValue / Position. For assets not currently held, it
// falls back to the portfolio's most-recent price DataFrame.
func (b *Batch) priceOf(ast asset.Asset) float64 {
	qty := b.portfolio.Position(ast)
	if qty != 0 {
		return b.portfolio.PositionValue(ast) / qty
	}

	// Fall back to price data for assets not yet held.
	prices := b.portfolio.Prices()
	if prices == nil {
		return 0
	}

	v := prices.Value(ast, data.MetricClose)
	if math.IsNaN(v) {
		return 0
	}

	return v
}
