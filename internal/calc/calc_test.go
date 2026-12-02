package calc

import (
	"fmt"
	"strings"
	"testing"

	"github.com/worldiety/einvoice-validator/internal/dom"
	"github.com/worldiety/einvoice-validator/internal/report"
)

// ciiLine describes a CII line item.
type ciiLine struct {
	id, parent, status    string
	qty, net, basis, rate string
	gross                 string // gross price allowance: "false:2.00" or "true:1.00"
	lineAC                []string
	total                 string
	category              string
}

func (l ciiLine) xml() string {
	var sb strings.Builder
	sb.WriteString("<ram:IncludedSupplyChainTradeLineItem><ram:AssociatedDocumentLineDocument><ram:LineID>" + l.id + "</ram:LineID>")
	if l.parent != "" {
		sb.WriteString("<ram:ParentLineID>" + l.parent + "</ram:ParentLineID>")
	}
	if l.status != "" {
		sb.WriteString("<ram:LineStatusReasonCode>" + l.status + "</ram:LineStatusReasonCode>")
	}
	sb.WriteString("</ram:AssociatedDocumentLineDocument><ram:SpecifiedTradeProduct><ram:Name>x</ram:Name></ram:SpecifiedTradeProduct><ram:SpecifiedLineTradeAgreement>")
	if l.gross != "" {
		ind, amount, _ := strings.Cut(l.gross, ":")
		sb.WriteString("<ram:GrossPriceProductTradePrice><ram:ChargeAmount>0</ram:ChargeAmount><ram:AppliedTradeAllowanceCharge><ram:ChargeIndicator><udt:Indicator>" +
			ind + "</udt:Indicator></ram:ChargeIndicator><ram:ActualAmount>" + amount + "</ram:ActualAmount></ram:AppliedTradeAllowanceCharge></ram:GrossPriceProductTradePrice>")
	}
	sb.WriteString("<ram:NetPriceProductTradePrice><ram:ChargeAmount>" + l.net + "</ram:ChargeAmount>")
	if l.basis != "" {
		sb.WriteString("<ram:BasisQuantity unitCode=\"H87\">" + l.basis + "</ram:BasisQuantity>")
	}
	cat := l.category
	if cat == "" {
		cat = "S"
	}
	sb.WriteString("</ram:NetPriceProductTradePrice></ram:SpecifiedLineTradeAgreement><ram:SpecifiedLineTradeDelivery><ram:BilledQuantity unitCode=\"H87\">" + l.qty +
		"</ram:BilledQuantity></ram:SpecifiedLineTradeDelivery><ram:SpecifiedLineTradeSettlement><ram:ApplicableTradeTax><ram:TypeCode>VAT</ram:TypeCode><ram:CategoryCode>" + cat +
		"</ram:CategoryCode><ram:RateApplicablePercent>" + l.rate + "</ram:RateApplicablePercent></ram:ApplicableTradeTax>")
	for _, ac := range l.lineAC {
		ind, amount, _ := strings.Cut(ac, ":")
		sb.WriteString("<ram:SpecifiedTradeAllowanceCharge><ram:ChargeIndicator><udt:Indicator>" + ind + "</udt:Indicator></ram:ChargeIndicator><ram:ActualAmount>" + amount + "</ram:ActualAmount></ram:SpecifiedTradeAllowanceCharge>")
	}
	if l.total != "" {
		sb.WriteString("<ram:SpecifiedTradeSettlementLineMonetarySummation><ram:LineTotalAmount>" + l.total + "</ram:LineTotalAmount></ram:SpecifiedTradeSettlementLineMonetarySummation>")
	}
	sb.WriteString("</ram:SpecifiedLineTradeSettlement></ram:IncludedSupplyChainTradeLineItem>")
	return sb.String()
}

// cii builds a CII invoice; docAC are "false:10.00:19" (indicator, amount,
// rate), summation the content of the header monetary summation.
func cii(lines []ciiLine, docAC []string, summation string) string {
	var sb strings.Builder
	sb.WriteString(`<rsm:CrossIndustryInvoice xmlns:rsm="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100" xmlns:ram="urn:un:unece:uncefact:data:standard:ReusableAggregateBusinessInformationEntity:100" xmlns:udt="urn:un:unece:uncefact:data:standard:UnqualifiedDataType:100"><rsm:SupplyChainTradeTransaction>`)
	for _, l := range lines {
		sb.WriteString(l.xml())
	}
	sb.WriteString("<ram:ApplicableHeaderTradeSettlement>")
	for _, ac := range docAC {
		// charge:amount:rate[:percent]; an empty amount is left out
		parts := strings.Split(ac, ":")
		sb.WriteString("<ram:SpecifiedTradeAllowanceCharge><ram:ChargeIndicator><udt:Indicator>" + parts[0] + "</udt:Indicator></ram:ChargeIndicator>")
		if len(parts) > 3 {
			sb.WriteString("<ram:CalculationPercent>" + parts[3] + "</ram:CalculationPercent>")
		}
		if parts[1] != "" {
			sb.WriteString("<ram:ActualAmount>" + parts[1] + "</ram:ActualAmount>")
		}
		sb.WriteString("<ram:CategoryTradeTax><ram:TypeCode>VAT</ram:TypeCode><ram:CategoryCode>S</ram:CategoryCode><ram:RateApplicablePercent>" + parts[2] +
			"</ram:RateApplicablePercent></ram:CategoryTradeTax></ram:SpecifiedTradeAllowanceCharge>")
	}
	sb.WriteString("<ram:SpecifiedTradeSettlementHeaderMonetarySummation>" + summation + "</ram:SpecifiedTradeSettlementHeaderMonetarySummation></ram:ApplicableHeaderTradeSettlement></rsm:SupplyChainTradeTransaction></rsm:CrossIndustryInvoice>")
	return sb.String()
}

func due(amount string) string { return "<ram:DuePayableAmount>" + amount + "</ram:DuePayableAmount>" }

func check(t *testing.T, xml string) []report.Finding {
	t.Helper()
	doc, err := dom.Parse([]byte(xml), dom.ParseOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return Check(doc)
}

func TestCheckCII(t *testing.T) {
	for _, c := range []struct {
		name string
		xml  string
		want string // the message of the single finding, "" for none
	}{
		{
			name: "consistent",
			xml:  cii([]ciiLine{{id: "1", qty: "3", net: "10.00", rate: "19"}, {id: "2", qty: "1", net: "5.55", rate: "7"}}, nil, due("41.64")),
		},
		{
			name: "quantity times price differs from the stated total",
			xml:  cii([]ciiLine{{id: "1", qty: "3", net: "10.00", rate: "19", total: "40.00"}}, nil, due("47.60")),
			want: "Payable total in XML is 47.60, but calculated total is 35.70 with tax basis 30.00 and with positions 30.00 = 30.00",
		},
		{
			name: "basis quantity, line and price allowances and charges",
			// 7 * (12.00 - 2.00) / 2 = 35.00; - 5.00 + 1.25 = 31.25; 19 %: 5.9375 -> 5.94
			xml: cii([]ciiLine{{id: "1", qty: "7", net: "10.00", basis: "2", gross: "false:2.00", rate: "19", lineAC: []string{"false:5.00", "true:1.25"}}}, nil, due("37.19")),
		},
		{
			name: "the VAT is rounded per category and rate, not per line",
			// 3 lines of 0.35 at 19 %: 3 * 0.0665 = 0.1995 -> 0.20 (per line: 0.21)
			xml: cii([]ciiLine{{id: "1", qty: "1", net: "0.35", rate: "19"}, {id: "2", qty: "1", net: "0.35", rate: "19"}, {id: "3", qty: "1", net: "0.35", rate: "19"}}, nil, due("1.25")),
		},
		{
			name: "a one cent rounding difference is reported",
			xml:  cii([]ciiLine{{id: "1", qty: "1", net: "0.35", rate: "19"}, {id: "2", qty: "1", net: "0.35", rate: "19"}, {id: "3", qty: "1", net: "0.35", rate: "19"}}, nil, due("1.26")),
			want: "Payable total in XML is 1.26, but calculated total is 1.25 with tax basis 1.05 and with positions 1.05 = 0.35 + 0.35 + 0.35",
		},
		{
			name: "document level allowances and charges with their own rates",
			// 100.00 (19 %) + 50.00 (7 %) - 10.00 (19 %) + 4.00 (7 %) = 144.00; VAT 17.10 + 3.78
			xml: cii([]ciiLine{{id: "1", qty: "1", net: "100.00", rate: "19"}, {id: "2", qty: "2", net: "25.00", rate: "7"}}, []string{"false:10.00:19", "true:4.00:7"}, due("164.88")),
		},
		{
			name: "prepaid and rounding amounts",
			xml: cii([]ciiLine{{id: "1", qty: "1", net: "99.99", rate: "19"}}, nil,
				"<ram:RoundingAmount>0.01</ram:RoundingAmount><ram:TotalPrepaidAmount>20</ram:TotalPrepaidAmount>"+due("99.00")),
		},
		{
			name: "the grand total is used without a due payable amount",
			xml:  cii([]ciiLine{{id: "1", qty: "1", net: "10.00", rate: "19"}}, nil, "<ram:GrandTotalAmount>11.90</ram:GrandTotalAmount>"),
		},
		{
			name: "the stated amount is rounded to two decimals before the comparison",
			xml:  cii([]ciiLine{{id: "1", qty: "1", net: "10.00", rate: "19"}}, nil, due("11.904")),
		},
		{
			name: "a rounding amount with three decimals makes the strings differ",
			xml:  cii([]ciiLine{{id: "1", qty: "1", net: "10.00", rate: "19"}}, nil, "<ram:RoundingAmount>0.000</ram:RoundingAmount>"+due("11.90")),
			want: "Payable total in XML is 11.90, but calculated total is 11.900 with tax basis 10.00 and with positions 10.00 = 10.00 and rounding amount 0.000",
		},
		{
			name: "without lines nothing is recalculated",
			xml:  cii(nil, nil, due("123.45")),
		},
		{
			name: "a malformed amount skips the check",
			xml:  cii([]ciiLine{{id: "1", qty: "1,5", net: "10.00", rate: "19"}}, nil, due("1.00")),
		},
		{
			name: "sub invoice lines: only DETAIL lines count",
			xml: cii([]ciiLine{
				{id: "01", status: "GROUP", qty: "1", net: "30.00", rate: "19", total: "30.00"},
				{id: "0101", parent: "01", status: "DETAIL", qty: "1", net: "10.00", rate: "19"},
				{id: "0102", parent: "01", status: "DETAIL", qty: "2", net: "10.00", rate: "19"},
				{id: "0103", parent: "01", status: "INFORMATION", qty: "1", net: "99.00", rate: "19"},
			}, nil, due("35.70")),
		},
		{
			name: "sub invoice lines: a GROUP total must match its children",
			xml: cii([]ciiLine{
				{id: "01", status: "GROUP", qty: "1", net: "31.00", rate: "19", total: "31.00"},
				{id: "0101", parent: "01", status: "DETAIL", qty: "1", net: "10.00", rate: "19"},
				{id: "0102", parent: "01", status: "DETAIL", qty: "2", net: "10.00", rate: "19"},
			}, nil, due("35.70")),
			want: "Sub invoice line hierarchy mismatch: GROUP line 01 has total 31.00 but sum of child lines is 30.00",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			fs := check(t, c.xml)
			if c.want == "" {
				if len(fs) != 0 {
					t.Fatalf("unexpected findings: %v", fs)
				}
				return
			}
			if len(fs) != 1 || fs[0].Message != c.want || fs[0].Severity != report.Warning || fs[0].Line == 0 {
				t.Fatalf("findings %v, want one warning %q", fs, c.want)
			}
		})
	}
}

func ubl(lines, docAC, totals string) string {
	return `<Invoice xmlns="urn:oasis:names:specification:ubl:schema:xsd:Invoice-2" xmlns:cac="urn:oasis:names:specification:ubl:schema:xsd:CommonAggregateComponents-2" xmlns:cbc="urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2">` +
		docAC + `<cac:LegalMonetaryTotal>` + totals + `</cac:LegalMonetaryTotal>` + lines + `</Invoice>`
}

func ublLine(id, qty, price, base, percent, extra string) string {
	b := ""
	if base != "" {
		b = `<cbc:BaseQuantity unitCode="C62">` + base + `</cbc:BaseQuantity>`
	}
	return fmt.Sprintf(`<cac:InvoiceLine><cbc:ID>%s</cbc:ID><cbc:InvoicedQuantity unitCode="C62">%s</cbc:InvoicedQuantity>%s<cac:Item><cbc:Name>x</cbc:Name><cac:ClassifiedTaxCategory><cbc:ID>S</cbc:ID><cbc:Percent>%s</cbc:Percent></cac:ClassifiedTaxCategory></cac:Item><cac:Price><cbc:PriceAmount currencyID="EUR">%s</cbc:PriceAmount>%s</cac:Price></cac:InvoiceLine>`,
		id, qty, extra, percent, price, b)
}

func TestCheckUBL(t *testing.T) {
	lineAllowance := `<cac:AllowanceCharge><cbc:ChargeIndicator>false</cbc:ChargeIndicator><cbc:Amount currencyID="EUR">2.00</cbc:Amount></cac:AllowanceCharge>`
	docAllowance := `<cac:AllowanceCharge><cbc:ChargeIndicator>false</cbc:ChargeIndicator><cbc:Amount currencyID="EUR">5.00</cbc:Amount><cac:TaxCategory><cbc:ID>S</cbc:ID><cbc:Percent>19</cbc:Percent></cac:TaxCategory></cac:AllowanceCharge>`
	// 4 * 25.00 / 2 = 50.00 - 2.00 = 48.00; - 5.00 = 43.00; 19 %: 8.17
	lines := ublLine("1", "4", "25.00", "2", "19", lineAllowance)
	if fs := check(t, ubl(lines, docAllowance, `<cbc:PrepaidAmount currencyID="EUR">1.17</cbc:PrepaidAmount><cbc:PayableAmount currencyID="EUR">50.00</cbc:PayableAmount>`)); len(fs) != 0 {
		t.Fatalf("unexpected findings: %v", fs)
	}
	if fs := check(t, ubl(lines, docAllowance, `<cbc:PayableAmount currencyID="EUR">51.17</cbc:PayableAmount>`)); len(fs) != 0 {
		t.Fatalf("unexpected findings: %v", fs)
	}
	fs := check(t, ubl(lines, docAllowance, `<cbc:PayableAmount currencyID="EUR">51.18</cbc:PayableAmount>`))
	if len(fs) != 1 || fs[0].RuleID != RulePayable || !strings.HasPrefix(fs[0].Message, "Payable total in XML is 51.18, but calculated total is 51.17 with tax basis 43.00") {
		t.Fatalf("findings %v", fs)
	}
	if !strings.HasSuffix(fs[0].Location, "/cac:LegalMonetaryTotal[1]/cbc:PayableAmount[1]") {
		t.Errorf("location %q", fs[0].Location)
	}
}

// TestDocumentAllowanceWithoutAmount checks document level allowances and
// charges without ActualAmount (BT-92, BT-99): Mustang takes the amount
// from the percentage of the line total, or skips the check without one.
// Such an allowance once made the check panic.
func TestDocumentAllowanceWithoutAmount(t *testing.T) {
	lines := []ciiLine{{id: "1", qty: "1", net: "100.00", rate: "19"}}
	for _, c := range []struct {
		name string
		ac   []string
		due  string
		want string
	}{
		// 100.00 - 10 % = 90.00; 19 %: 17.10
		{"allowance with percentage", []string{"false::19:10"}, "107.10", ""},
		{"wrong total with percentage", []string{"false::19:10"}, "119.00", "Payable total in XML is 119.00, but calculated total is 107.10"},
		// 100.00 + 2.5 % = 102.50; 19 %: 19.475 -> 19.48
		{"charge with percentage", []string{"true::19:2.5"}, "121.98", ""},
		{"allowance without amount and percentage", []string{"false::19"}, "1.00", ""},
		{"charge without amount and percentage", []string{"true::19"}, "1.00", ""},
	} {
		fs := check(t, cii(lines, c.ac, due(c.due)))
		switch {
		case c.want == "" && len(fs) > 0:
			t.Errorf("%s: %v", c.name, fs)
		case c.want != "" && (len(fs) != 1 || !strings.HasPrefix(fs[0].Message, c.want)):
			t.Errorf("%s: %v, want %q", c.name, fs, c.want)
		}
	}
}

func FuzzCheck(f *testing.F) {
	f.Add(cii([]ciiLine{{id: "1", qty: "3", net: "10.00", rate: "19", gross: "false:1", lineAC: []string{"true:1"}}}, []string{"false:1:7"}, due("1")))
	f.Add(cii([]ciiLine{{id: "1", qty: "1", net: "100.00", rate: "19"}}, []string{"false::19:10", "true::7"}, due("1")))
	f.Add(ubl(ublLine("1", "1", "1", "0", "19", ""), "", "<cbc:PayableAmount>1</cbc:PayableAmount>"))
	f.Fuzz(func(t *testing.T, xml string) {
		doc, err := dom.Parse([]byte(xml), dom.ParseOptions{})
		if err != nil {
			return
		}
		recalculate(doc) // unguarded, so that a panic fails
	})
}

func TestGuard(t *testing.T) {
	want := []report.Finding{finding(RulePayable, "x", nil)}
	if got := guard(func() []report.Finding { return want }); len(got) != 1 || got[0] != want[0] {
		t.Errorf("without panic: %v", got)
	}
	got := guard(func() []report.Finding {
		var p *dec
		return []report.Finding{finding(RulePayable, p.String(), nil)}
	})
	if len(got) != 1 || got[0].RuleID != RuleInternal || got[0].Severity != report.Warning ||
		got[0].Source != report.SourceCalculation || !strings.Contains(got[0].Message, "nil pointer dereference") {
		t.Errorf("with panic: %v", got)
	}
}
