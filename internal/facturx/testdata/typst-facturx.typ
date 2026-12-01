#set document(title: "Invoice RE-2026-0001", author: "Example Seller GmbH")
#set page(paper: "a4", margin: 2cm)
#set text(lang: "de")

#pdf.attach(
  "factur-x.xml",
  relationship: "alternative",
  mime-type: "text/xml",
  description: "Factur-X invoice",
)

= Rechnung RE-2026-0001

Example Seller GmbH · Example Street 1 · 26121 Oldenburg

#table(
  columns: (1fr, auto),
  [Consulting], [100,00 €],
  [USt. 19 %], [19,00 €],
  [*Summe*], [*119,00 €*],
)
