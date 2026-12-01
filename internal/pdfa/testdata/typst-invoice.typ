#set document(title: "Invoice RE-2026-0001", author: "Example Seller GmbH", keywords: ("invoice", "test"))
#set page(paper: "a4", margin: 2cm)
#set text(lang: "de")

= Rechnung RE-2026-0001

Example Seller GmbH · Example Street 1 · 26121 Oldenburg

#v(1em)
Example Buyer AG \
Sample Road 2 \
10115 Berlin

#v(1em)
#table(
  columns: (1fr, auto, auto),
  fill: (x, y) => if y == 0 { rgb("#dde4ee") },
  [*Position*], [*Menge*], [*Betrag*],
  [Consulting], [1 h], [100,00 €],
  [USt. 19 %], [], [19,00 €],
  [*Summe*], [], [*119,00 €*],
)

#rect(width: 4cm, height: 1cm, fill: rgb(230, 240, 40), stroke: luma(40%))

#image(bytes("<svg xmlns='http://www.w3.org/2000/svg' width='60' height='30'><rect width='60' height='30' fill='#3060a0'/><circle cx='15' cy='15' r='10' fill='#f0c020'/></svg>"), width: 3cm)

Zahlbar bis 31.12.2026. Mehr unter #link("https://example.com")[example.com].

`monospace text: 0123456789`
