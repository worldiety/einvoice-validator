// SPDX-License-Identifier: Apache-2.0
//
// This file is a Go port of parts of the Mustang project
// (https://www.mustangproject.org): Mustangproject, Copyright 2014 Jochen
// Staerk. It was translated from Java to Go and modified by worldiety GmbH
// in 2026.
//
// Licensed under the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License. You may obtain
// a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package calc recalculates the totals of an invoice as the Mustang
// validator does (org.mustangproject.validator.XMLValidator#checkArithmetics,
// Mustang 2.26.0).
//
// Mustang imports the invoice into its object model (ZUGFeRDInvoiceImporter,
// Item, Charge), recalculates every line from quantity, price, basis
// quantity and the line and price allowances and charges (LineCalculator),
// adds the document level allowances and charges and the VAT per category
// and rate (TransactionCalculator), and compares the resulting amount due
// with the stated one. A difference is reported as a warning, as is a
// GROUP line of the sub invoice line hierarchy (EXTENDED) whose total
// differs from the sum of its children.
//
// The port keeps Mustang's arithmetic exactly, including its rounding
// (each line net amount and each VAT amount per category and rate HALF_UP
// to two decimals, the comparison of the amounts as strings), its choice of
// elements by local name only, and its defaults (category code "S" for
// allowances and charges without one, "S" or "Z" by rate for UBL lines).
// Where Mustang's importer would abort with an exception other than its
// arithmetic one (a missing price, a malformed number), the check is
// skipped: such documents violate the schema, which is reported elsewhere.
package calc

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/report"
)

// Rule IDs of the findings.
const (
	// RulePayable: the recalculated amount due differs from the stated one.
	RulePayable = "CALC-PAYABLE"
	// RuleGroup: a GROUP line total differs from the sum of its children.
	RuleGroup = "CALC-GROUP"
	// RuleInternal: the recalculation was aborted by an internal error.
	RuleInternal = "CALC-INTERNAL"
)

// errSkip aborts the check where Mustang's importer would throw an
// exception that is not an ArithmeticException.
var errSkip = errors.New("calc: document cannot be imported")

// allowanceCharge is a Mustang Charge or Allowance.
type allowanceCharge struct {
	amount     *dec // ActualAmount, Amount, AppliedAmount
	percent    *dec // CalculationPercent, MultiplierFactorNumeric
	taxPercent *dec // RateApplicablePercent, Percent
	category   *string
}

// valueProvider is Mustang's IAbsoluteValueProvider.
type valueProvider struct {
	value    func() (dec, error)
	quantity *dec // nil means ONE, the interface default
}

// totalAmount is Charge#getTotalAmount(IAbsoluteValueProvider).
func (ac allowanceCharge) totalAmount(p valueProvider) (dec, error) {
	if ac.amount != nil {
		return *ac.amount, nil
	}
	if ac.percent == nil {
		return dec{}, errSkip // "percent must be set"
	}
	v, err := p.value()
	if err != nil {
		return dec{}, err
	}
	single := v.mul(decOne.sub(ac.percent.div(dec100, 18)))
	diff := v.sub(single)
	q := decOne
	if p.quantity != nil {
		q = *p.quantity
	}
	return diff.mul(q), nil
}

// product is the part of Mustang's Product the calculation uses.
type product struct {
	vatPercent *dec
	category   *string
	allowances []allowanceCharge // price allowances, per unit
	charges    []allowanceCharge // price charges, per unit
}

// categoryCode is Product#getTaxCategoryCode.
func (p *product) categoryCode() string {
	if p.category != nil {
		return *p.category
	}
	if p.vatPercent == nil || p.vatPercent.isZero() {
		return "Z"
	}
	return "S"
}

// item is the part of Mustang's Item the calculation uses.
type item struct {
	node       *dom.Node
	id         *string
	parentID   *string
	status     *string // LineStatusReasonCode
	price      *dec
	basisQty   dec
	quantity   *dec
	lineTotal  *dec
	product    *product
	allowances []allowanceCharge // line allowances
	charges    []allowanceCharge // line charges
}

func (it *item) relevant() bool {
	return it.status == nil || *it.status == "DETAIL"
}

func (it *item) isGroup() bool { return it.status != nil && *it.status == "GROUP" }

// line is the result of Mustang's LineCalculator.
type line struct {
	net, vat dec
}

// calculate is the LineCalculator constructor.
func (it *item) calculate() (line, error) {
	basisQty := it.basisQty
	if basisQty.isZero() {
		basisQty = decOne.setScale(4)
	}
	itemBasis := valueProvider{
		value: func() (dec, error) {
			if it.price == nil {
				return dec{}, errSkip
			}
			return it.price.div(basisQty, 18), nil
		},
		quantity: it.quantity,
	}
	allowanceItemTotal := decZero
	for _, a := range it.allowances {
		v, err := a.totalAmount(itemBasis)
		if err != nil {
			return line{}, err
		}
		allowanceItemTotal = allowanceItemTotal.add(v)
	}
	for _, c := range it.charges {
		v, err := c.totalAmount(itemBasis)
		if err != nil {
			return line{}, err
		}
		allowanceItemTotal = allowanceItemTotal.sub(v)
	}
	vatPercent := decZero
	if it.product.vatPercent != nil {
		vatPercent = *it.product.vatPercent
	}
	quantity := decZero
	if it.quantity != nil {
		quantity = *it.quantity
	}
	if it.price == nil {
		return line{}, errSkip
	}
	perUnit := valueProvider{value: func() (dec, error) { return *it.price, nil }}
	delta := decZero
	for _, a := range it.product.allowances {
		v, err := a.totalAmount(perUnit)
		if err != nil {
			return line{}, err
		}
		delta = delta.sub(v)
	}
	for _, c := range it.product.charges {
		v, err := c.totalAmount(perUnit)
		if err != nil {
			return line{}, err
		}
		delta = delta.add(v)
	}
	price := it.price.add(delta)
	net := quantity.mul(price).div(basisQty, 18).
		sub(allowanceItemTotal.setScale(2)).
		setScale(2)
	if net.isZero() && it.isGroup() && it.lineTotal != nil {
		// GROUP lines may omit their price: keep the stated total
		net = *it.lineTotal
	}
	return line{net: net, vat: net.mul(vatPercent.percent())}, nil
}

// invoice is the part of Mustang's Invoice the calculation uses.
type invoice struct {
	items      []*item
	charges    []allowanceCharge
	allowances []allowanceCharge
	logistics  []allowanceCharge // SpecifiedLogisticsServiceCharge
	prepaid    *dec
	rounding   *dec
	payable    *dec      // DuePayableAmount, PayableAmount
	payableAt  *dom.Node // the element of payable
	grandTotal *dec      // GrandTotalAmount, TaxInclusiveAmount
	grandAt    *dom.Node
}

// vatAmount is Mustang's VATAmount.
type vatAmount struct {
	category   string
	percent    dec
	calculated dec
}

// calculator is Mustang's TransactionCalculator.
type calculator struct {
	inv   *invoice
	lines map[*item]line
}

func (c *calculator) line(it *item) (line, error) {
	if l, ok := c.lines[it]; ok {
		return l, nil
	}
	l, err := it.calculate()
	if err != nil {
		return line{}, err
	}
	c.lines[it] = l
	return l, nil
}

// total is getTotal: the net amounts of the calculation relevant lines.
func (c *calculator) total() (dec, error) {
	sum := decZero
	for _, it := range c.inv.items {
		if !it.relevant() {
			continue
		}
		l, err := c.line(it)
		if err != nil {
			return dec{}, err
		}
		sum = sum.add(l.net)
	}
	return sum, nil
}

func (c *calculator) docProvider() valueProvider {
	return valueProvider{value: c.total}
}

// rounded is getRoundedTotalAmount.
func (c *calculator) rounded(ac allowanceCharge) (dec, error) {
	v, err := ac.totalAmount(c.docProvider())
	if err != nil {
		return dec{}, err
	}
	return v.setScale(2), nil
}

// taxBasis is getTaxBasis.
func (c *calculator) taxBasis() (dec, error) {
	total, err := c.total()
	if err != nil {
		return dec{}, err
	}
	charges, allowances := decZero, decZero
	for _, ch := range c.inv.charges {
		v, err := c.rounded(ch)
		if err != nil {
			return dec{}, err
		}
		charges = charges.add(v)
	}
	for _, l := range c.inv.logistics {
		charges = charges.add(*l.amount)
	}
	for _, a := range c.inv.allowances {
		v, err := c.rounded(a)
		if err != nil {
			return dec{}, err
		}
		allowances = allowances.add(v)
	}
	return total.add(charges.setScale(2)).sub(allowances.setScale(2)).setScale(2), nil
}

// vatAmounts is getVATAmountList: the VAT per category code and rate.
func (c *calculator) vatAmounts() ([]*vatAmount, error) {
	var res []*vatAmount
	index := map[string]*vatAmount{}
	merge := func(category string, percent, calculated dec) {
		// getCurrentVatAmount: the same category and an equal rate
		key := category + "\x00" + percent.normalized()
		if va, ok := index[key]; ok {
			va.calculated = va.calculated.add(calculated)
			return
		}
		va := &vatAmount{category: category, percent: percent, calculated: calculated}
		index[key] = va
		res = append(res, va)
	}
	for _, it := range c.inv.items {
		if !it.relevant() {
			continue
		}
		percent := decZero
		if it.product.vatPercent != nil {
			percent = *it.product.vatPercent
		}
		l, err := c.line(it)
		if err != nil {
			return nil, err
		}
		merge(it.product.categoryCode(), percent, l.vat)
	}
	docLevel := func(list []allowanceCharge, sign int, round bool) error {
		for _, ac := range list {
			if ac.taxPercent == nil {
				continue
			}
			category := "S"
			if ac.category != nil {
				category = *ac.category
			}
			var basis dec
			if round {
				// an allowance or charge without amount has its amount
				// from the percentage (getRoundedTotalAmount)
				var err error
				if basis, err = c.rounded(ac); err != nil {
					return err
				}
			} else {
				basis = *ac.amount // logistics charges are imported with amount only
			}
			if sign < 0 {
				basis = basis.neg()
			}
			merge(category, *ac.taxPercent, basis.mul(ac.taxPercent.percent()))
		}
		return nil
	}
	if err := docLevel(c.inv.charges, 1, true); err != nil {
		return nil, err
	}
	if err := docLevel(c.inv.allowances, -1, true); err != nil {
		return nil, err
	}
	if err := docLevel(c.inv.logistics, 1, false); err != nil {
		return nil, err
	}
	return res, nil
}

// duePayable is getDuePayable.
func (c *calculator) duePayable() (dec, error) {
	basis, err := c.taxBasis()
	if err != nil {
		return dec{}, err
	}
	vats, err := c.vatAmounts()
	if err != nil {
		return dec{}, err
	}
	grand := decZero
	for _, va := range vats {
		grand = grand.add(va.calculated.setScale(2))
	}
	grand = grand.add(basis)
	prepaid := decZero
	if c.inv.prepaid != nil {
		prepaid = c.inv.prepaid.setScale(2)
	}
	res := grand.sub(prepaid)
	if c.inv.rounding != nil {
		res = res.add(*c.inv.rounding)
	}
	return res, nil
}

// Check recalculates the invoice in doc (a CII CrossIndustryInvoice or a
// UBL Invoice or CreditNote) and reports differences as warnings. A panic
// caused by unexpected input is reported as a warning with the rule ID
// [RuleInternal], so that it does not stop the validation.
func Check(doc *dom.Node) []report.Finding {
	return guard(func() []report.Finding { return recalculate(doc) })
}

// guard returns the findings of f or, if f panics, a finding for the panic.
func guard(f func() []report.Finding) (res []report.Finding) {
	defer func() {
		if r := recover(); r != nil {
			res = []report.Finding{finding(RuleInternal, fmt.Sprintf("The recalculation was aborted by an internal error: %v", r), nil)}
		}
	}()
	return f()
}

func recalculate(doc *dom.Node) []report.Finding {
	inv, err := importInvoice(doc)
	if err != nil || len(inv.items) == 0 {
		// Mustang recalculates only invoices with lines
		return nil
	}
	c := &calculator{inv: inv, lines: map[*item]line{}}
	due, err := c.duePayable()
	if err != nil {
		return nil
	}
	stated, at := inv.payable, inv.payableAt
	if stated == nil {
		stated, at = inv.grandTotal, inv.grandAt
	}
	if stated == nil {
		return nil
	}
	if got, want := due.String(), stated.setScale(2).String(); got != want {
		return []report.Finding{finding(RulePayable, "Payable total in XML is "+want+", but calculated total is "+got+c.details(), at)}
	}
	return c.checkHierarchy()
}

// details is the explanation Mustang appends to its message.
func (c *calculator) details() string {
	basis, err := c.taxBasis()
	if err != nil {
		return ""
	}
	total, err := c.total()
	if err != nil {
		return ""
	}
	nets := make([]string, 0, len(c.inv.items))
	for _, it := range c.inv.items {
		l, err := c.line(it)
		if err != nil {
			return ""
		}
		nets = append(nets, l.net.String())
	}
	s := " with tax basis " + basis.String() + " and with positions " + total.String() + " = " + strings.Join(nets, " + ")
	if c.inv.rounding != nil {
		s += " and rounding amount " + c.inv.rounding.String()
	}
	return s
}

// checkHierarchy is checkSubInvoiceLineHierarchy: every GROUP line total
// must equal the sum of its DETAIL and GROUP children. Unlike Mustang, the
// children are indexed, so that the effort stays linear.
func (c *calculator) checkHierarchy() []report.Finding {
	if !slices.ContainsFunc(c.inv.items, func(it *item) bool { return it.status != nil }) {
		return nil
	}
	children := map[string][]*item{}
	for _, it := range c.inv.items {
		if it.parentID != nil && (it.status != nil && (*it.status == "DETAIL" || *it.status == "GROUP")) {
			children[*it.parentID] = append(children[*it.parentID], it)
		}
	}
	var res []report.Finding
	for _, g := range c.inv.items {
		if !g.isGroup() || g.id == nil {
			continue
		}
		sum := decZero
		for _, child := range children[*g.id] {
			l, err := c.line(child)
			if err != nil {
				return res
			}
			sum = sum.add(l.net)
		}
		l, err := c.line(g)
		if err != nil {
			return res
		}
		if sum.cmp(l.net) != 0 {
			res = append(res, finding(RuleGroup, "Sub invoice line hierarchy mismatch: GROUP line "+*g.id+
				" has total "+l.net.String()+" but sum of child lines is "+sum.String(), g.node))
		}
	}
	return res
}

func finding(rule, msg string, at *dom.Node) report.Finding {
	f := report.Finding{Source: report.SourceCalculation, Severity: report.Warning, RuleID: rule, Message: msg}
	if at != nil {
		f.Location = path(at)
		f.Line, f.Column = at.Line(), at.Column()
	}
	return f
}

// path returns an XPath of the form /p:a[1]/p:b[2] for an element.
func path(n *dom.Node) string {
	var steps []string
	for ; n != nil && n.Kind() == dom.ElementNode; n = n.Parent() {
		pos := 1
		if p := n.Parent(); p != nil {
			for s := range p.ChildElements() {
				if s == n {
					break
				}
				if s.LocalName() == n.LocalName() && s.NamespaceURI() == n.NamespaceURI() {
					pos++
				}
			}
		}
		steps = append(steps, n.Name()+"["+itoa(pos)+"]")
	}
	slices.Reverse(steps)
	return "/" + strings.Join(steps, "/")
}

func itoa(i int) string { return intDec(int64(i)).String() }
