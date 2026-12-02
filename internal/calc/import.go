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

package calc

import (
	"strings"

	"github.com/worldiety/einvoice-validator/internal/dom"
)

// This file ports the parts of Mustang's ZUGFeRDInvoiceImporter#extractInto
// and Item(NodeList, boolean) that feed the calculation. Like Mustang, it
// selects elements by local name only, so the same code reads CII and UBL.

// javaTrim is String#trim: it strips the characters up to U+0020.
func javaTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return r <= ' ' })
}

// nodeMap is Mustang's NodeMap: the element children of a node by local name.
type nodeMap []*dom.Node

func children(n *dom.Node) nodeMap {
	var m nodeMap
	for c := range n.ChildElements() {
		m = append(m, c)
	}
	return m
}

// node is NodeMap#getNode: the first child with one of the names.
func (m nodeMap) node(names ...string) *dom.Node {
	for _, c := range m {
		for _, name := range names {
			if c.LocalName() == name {
				return c
			}
		}
	}
	return nil
}

// all is NodeMap#getAllNodes.
func (m nodeMap) all(names ...string) []*dom.Node {
	var res []*dom.Node
	for _, c := range m {
		for _, name := range names {
			if c.LocalName() == name {
				res = append(res, c)
				break
			}
		}
	}
	return res
}

// sub is NodeMap#getAsNodeMap: the children of the first match, if it has
// any child nodes.
func (m nodeMap) sub(names ...string) (nodeMap, bool) {
	n := m.node(names...)
	if n == nil || len(n.Children()) == 0 {
		return nil, false
	}
	return children(n), true
}

// str is NodeMap#getAsString: the untrimmed text content of the first match.
func (m nodeMap) str(names ...string) *string {
	n := m.node(names...)
	if n == nil {
		return nil
	}
	s := n.StringValue()
	return &s
}

// num is NodeMap#getAsBigDecimal: an unparsable number counts as absent.
func (m nodeMap) num(names ...string) *dec {
	s := m.str(names...)
	if s == nil {
		return nil
	}
	d, ok := parseDec(javaTrim(*s))
	if !ok {
		return nil
	}
	return &d
}

// mustNum is new BigDecimal(s): an unparsable number aborts the import.
func mustNum(s string) (*dec, error) {
	d, ok := parseDec(s)
	if !ok {
		return nil, errSkip
	}
	return &d, nil
}

// elements returns the elements of doc in document order.
func elements(doc *dom.Node) []*dom.Node {
	var res []*dom.Node
	for n := range doc.Descendants() {
		if n.Kind() == dom.ElementNode {
			res = append(res, n)
		}
	}
	return res
}

func importInvoice(doc *dom.Node) (*invoice, error) {
	els := elements(doc)
	inv := &invoice{}
	// first (//A/B | //C/D) in document order
	first := func(pairs ...[2]string) *dom.Node {
		for _, e := range els {
			p := e.Parent()
			if p == nil || p.Kind() != dom.ElementNode {
				continue
			}
			for _, pair := range pairs {
				if p.LocalName() == pair[0] && e.LocalName() == pair[1] {
					return e
				}
			}
		}
		return nil
	}
	firstNum := func(n *dom.Node) (*dec, error) {
		if n == nil {
			return nil, nil
		}
		return mustNum(javaTrim(n.StringValue()))
	}

	var err error
	inv.grandAt = first([2]string{"SpecifiedTradeSettlementMonetarySummation", "GrandTotalAmount"},
		[2]string{"SpecifiedTradeSettlementHeaderMonetarySummation", "GrandTotalAmount"},
		[2]string{"LegalMonetaryTotal", "TaxInclusiveAmount"})
	if inv.grandTotal, err = firstNum(inv.grandAt); err != nil {
		return nil, err
	}
	for _, e := range els {
		if e.LocalName() == "TotalPrepaidAmount" || e.LocalName() == "PrepaidAmount" {
			if inv.prepaid, err = mustNum(javaTrim(e.StringValue())); err != nil {
				return nil, err
			}
			break
		}
	}
	inv.payableAt = first([2]string{"SpecifiedTradeSettlementHeaderMonetarySummation", "DuePayableAmount"},
		[2]string{"LegalMonetaryTotal", "PayableAmount"})
	if inv.payable, err = firstNum(inv.payableAt); err != nil {
		return nil, err
	}
	// extractString: the string value of the first node, if not empty
	if n := first([2]string{"SpecifiedTradeSettlementHeaderMonetarySummation", "RoundingAmount"},
		[2]string{"LegalMonetaryTotal", "PayableRoundingAmount"}); n != nil && n.StringValue() != "" {
		if inv.rounding, err = mustNum(javaTrim(n.StringValue())); err != nil {
			return nil, err
		}
	}

	for _, e := range els {
		switch e.LocalName() {
		case "IncludedSupplyChainTradeLineItem", "InvoiceLine", "CreditNoteLine":
			it, err := importItem(e)
			if err != nil {
				return nil, err
			}
			inv.items = append(inv.items, it)
		}
	}
	if len(inv.items) == 0 {
		return inv, nil // Mustang reads the charges only for invoices with lines
	}

	root := doc.DocumentElement()
	for _, e := range els {
		p := e.Parent()
		isHeader := p != nil && p.Kind() == dom.ElementNode && p.LocalName() == "ApplicableHeaderTradeSettlement"
		switch {
		case isHeader && e.LocalName() == "SpecifiedTradeAllowanceCharge",
			p == root && e.LocalName() == "AllowanceCharge" && (root.LocalName() == "Invoice" || root.LocalName() == "CreditNote"):
			ac, isCharge, err := importDocAllowanceCharge(e)
			if err != nil {
				return nil, err
			}
			if isCharge {
				inv.charges = append(inv.charges, ac)
			} else {
				inv.allowances = append(inv.allowances, ac)
			}
		}
	}
	for _, e := range els {
		p := e.Parent()
		if e.LocalName() != "SpecifiedLogisticsServiceCharge" || p == nil || p.Kind() != dom.ElementNode || p.LocalName() != "ApplicableHeaderTradeSettlement" {
			continue
		}
		var amount, taxPercent *string
		for c := range e.ChildElements() {
			switch c.LocalName() {
			case "AppliedAmount":
				s := javaTrim(c.StringValue())
				amount = &s
			case "AppliedTradeTax":
				for t := range c.ChildElements() {
					if t.LocalName() == "RateApplicablePercent" {
						s := javaTrim(t.StringValue())
						taxPercent = &s
					}
				}
			}
		}
		if amount == nil {
			continue
		}
		var ac allowanceCharge
		if ac.amount, err = mustNum(*amount); err != nil {
			return nil, err
		}
		if taxPercent != nil {
			if ac.taxPercent, err = mustNum(*taxPercent); err != nil {
				return nil, err
			}
		}
		inv.logistics = append(inv.logistics, ac)
	}
	return inv, nil
}

// importDocAllowanceCharge reads a document level allowance or charge
// (CII SpecifiedTradeAllowanceCharge, UBL AllowanceCharge). As in Mustang,
// a later child of the same name overrides an earlier one.
func importDocAllowanceCharge(n *dom.Node) (allowanceCharge, bool, error) {
	isCharge := true
	var amount, basis, percent, taxPercent, category *string
	for c := range n.ChildElements() {
		text := func() *string { s := javaTrim(c.StringValue()); return &s }
		switch c.LocalName() {
		case "ChargeIndicator":
			switch v := javaTrim(c.StringValue()); {
			case strings.EqualFold(v, "false"):
				isCharge = false
			case strings.EqualFold(v, "true"):
				isCharge = true
			default:
				for i := range c.ChildElements() {
					if i.LocalName() == "Indicator" {
						isCharge = strings.EqualFold(javaTrim(i.StringValue()), "true")
					}
				}
			}
		case "ActualAmount", "Amount":
			amount = text()
		case "BasisAmount", "BaseAmount":
			basis = text()
		case "CalculationPercent", "MultiplierFactorNumeric":
			percent = text()
		case "CategoryTradeTax", "TaxCategory":
			for t := range c.ChildElements() {
				switch t.LocalName() {
				case "RateApplicablePercent", "ApplicablePercent", "Percent":
					s := javaTrim(t.StringValue())
					taxPercent = &s
				case "CategoryCode", "ID":
					s := javaTrim(t.StringValue())
					category = &s
				}
			}
		}
	}
	var ac allowanceCharge
	var err error
	if amount != nil {
		if ac.amount, err = mustNum(*amount); err != nil {
			return ac, false, err
		}
	}
	if percent != nil {
		if ac.percent, err = mustNum(*percent); err != nil {
			return ac, false, err
		}
	}
	if basis != nil {
		if _, err = mustNum(*basis); err != nil {
			return ac, false, err
		}
	}
	if taxPercent != nil {
		if ac.taxPercent, err = mustNum(*taxPercent); err != nil {
			return ac, false, err
		}
	}
	ac.category = category
	return ac, isCharge, nil
}

// importItem is Item(NodeList, false): it reads a CII
// IncludedSupplyChainTradeLineItem or a UBL InvoiceLine or CreditNoteLine.
func importItem(n *dom.Node) (*item, error) {
	it := &item{node: n, basisQty: decOne}
	m := children(n)
	var err error

	// UBL
	if icnm, ok := m.sub("Item"); ok {
		it.product = &product{}
		if tax, ok := icnm.sub("ClassifiedTaxCategory"); ok {
			if p := tax.num("Percent"); p != nil {
				it.product.vatPercent = p
			}
		}
	}
	if adld, ok := m.sub("AssociatedDocumentLineDocument"); ok {
		if s := adld.str("LineID"); s != nil {
			it.id = s
		}
		it.parentID = adld.str("ParentLineID")
		it.status = adld.str("LineStatusReasonCode")
	}
	if price, ok := m.sub("Price"); ok {
		if p := price.num("PriceAmount"); p != nil {
			it.price = p
		}
		if q := price.num("BaseQuantity"); q != nil {
			it.basisQty = *q
		}
		if ac, ok := price.sub("AllowanceCharge"); ok {
			indicator := ac.str("ChargeIndicator")
			amount := ac.num("Amount")
			if indicator != nil && amount != nil {
				var pac allowanceCharge
				pac.amount = amount
				if s := ac.str("MultiplierFactorNumeric"); s != nil {
					if pac.percent, err = mustNum(*s); err != nil {
						return nil, err
					}
				}
				if s := ac.str("BaseAmount"); s != nil {
					if _, err = mustNum(*s); err != nil {
						return nil, err
					}
				}
				if it.product == nil || it.price == nil {
					return nil, errSkip
				}
				if strings.EqualFold(*indicator, "true") {
					it.product.charges = append(it.product.charges, pac)
					p := it.price.sub(*amount)
					it.price = &p
				} else {
					it.product.allowances = append(it.product.allowances, pac)
					p := it.price.add(*amount)
					it.price = &p
				}
			}
		}
	}
	if q := m.node("InvoicedQuantity", "CreditedQuantity"); q != nil {
		if it.quantity, err = mustNum(javaTrim(q.StringValue())); err != nil {
			return nil, err
		}
		if _, ok := q.Attr("", "unitCode"); !ok || it.product == nil {
			return nil, errSkip // Product#setUnit on a missing product or attribute
		}
	}
	if s := m.str("ID"); s != nil {
		it.id = s
	}

	// CII
	if it.product == nil {
		it.product = &product{}
	}
	if agreement, ok := m.sub("SpecifiedLineTradeAgreement", "SpecifiedSupplyChainTradeAgreement"); ok {
		if net, ok := agreement.sub("NetPriceProductTradePrice"); ok {
			if p := net.num("ChargeAmount"); p != nil {
				it.price = p
			}
			if q := net.num("BasisQuantity"); q != nil {
				it.basisQty = *q
			}
		}
		if gross, ok := agreement.sub("GrossPriceProductTradePrice"); ok {
			for _, atac := range gross.all("AppliedTradeAllowanceCharge") {
				ac, isCharge, ok, err := importLineAllowanceCharge(children(atac))
				if err != nil {
					return nil, err
				}
				if !ok {
					continue
				}
				// Charge#getTotalAmount(): the amount, or none for a percentage
				if ac.amount == nil || it.price == nil {
					return nil, errSkip
				}
				if isCharge {
					it.product.charges = append(it.product.charges, ac)
					p := it.price.sub(*ac.amount)
					it.price = &p
				} else {
					it.product.allowances = append(it.product.allowances, ac)
					p := it.price.add(*ac.amount)
					it.price = &p
				}
			}
		}
	}
	if delivery, ok := m.sub("SpecifiedLineTradeDelivery", "SpecifiedSupplyChainTradeDelivery"); ok {
		if q := delivery.node("BilledQuantity", "RequestedQuantity", "DespatchedQuantity"); q != nil {
			if it.quantity, err = mustNum(javaTrim(q.StringValue())); err != nil {
				return nil, err
			}
		}
	}
	if settlement, ok := m.sub("SpecifiedLineTradeSettlement", "SpecifiedSupplyChainTradeSettlement"); ok {
		if tax, ok := settlement.sub("ApplicableTradeTax"); ok {
			if p := tax.num("RateApplicablePercent", "ApplicablePercent"); p != nil {
				it.product.vatPercent = p
			}
			if s := tax.str("CategoryCode"); s != nil {
				it.product.category = s
			}
		}
		for _, stac := range settlement.all("SpecifiedTradeAllowanceCharge") {
			ac, isCharge, ok, err := importLineAllowanceCharge(children(stac))
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			if isCharge {
				it.charges = append(it.charges, ac)
			} else {
				it.allowances = append(it.allowances, ac)
			}
		}
		if sum, ok := settlement.sub("SpecifiedTradeSettlementLineMonetarySummation"); ok {
			if t := sum.num("LineTotalAmount"); t != nil {
				lt := t.setScale(max(2, t.s))
				it.lineTotal = &lt
			}
		}
	}

	// UBL line allowances and charges
	for _, stac := range m.all("AllowanceCharge") {
		ac := children(stac)
		indicator := ac.str("ChargeIndicator")
		if indicator == nil {
			return nil, errSkip
		}
		var lac allowanceCharge
		if s := ac.str("MultiplierFactorNumeric"); s != nil {
			if lac.percent, err = mustNum(*s); err != nil {
				return nil, err
			}
		}
		if s := ac.str("Amount"); s != nil {
			if lac.amount, err = mustNum(*s); err != nil {
				return nil, err
			}
		}
		if strings.EqualFold(*indicator, "false") {
			it.allowances = append(it.allowances, lac)
		} else {
			it.charges = append(it.charges, lac)
		}
	}
	return it, nil
}

// importLineAllowanceCharge reads a CII AppliedTradeAllowanceCharge or a
// line level SpecifiedTradeAllowanceCharge. ok is false if it has no
// ChargeIndicator with content, which Mustang skips.
func importLineAllowanceCharge(m nodeMap) (ac allowanceCharge, isCharge, ok bool, err error) {
	ci, ok := m.sub("ChargeIndicator")
	if !ok {
		return ac, false, false, nil
	}
	indicator := ci.str("Indicator")
	if indicator == nil {
		return ac, false, false, errSkip // Optional#get on an empty Optional
	}
	if s := m.str("ActualAmount"); s != nil {
		if ac.amount, err = mustNum(javaTrim(*s)); err != nil {
			return ac, false, false, err
		}
	}
	if s := m.str("CalculationPercent"); s != nil {
		if ac.percent, err = mustNum(javaTrim(*s)); err != nil {
			return ac, false, false, err
		}
	}
	if s := m.str("BasisAmount"); s != nil {
		if _, err = mustNum(javaTrim(*s)); err != nil {
			return ac, false, false, err
		}
	}
	return ac, !strings.EqualFold(*indicator, "false"), true, nil
}
