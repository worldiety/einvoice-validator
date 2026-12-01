#set document(title: "Variety", author: "Test")
#set page(paper: "a4", margin: 2cm)

// only the fonts bundled with typst are used
#text(font: "Libertinus Serif")[Libertinus: Grüße, Straße, 100 € – „quotes“]

#text(font: "DejaVu Sans Mono")[DejaVu Sans Mono: 0123456789 ÄÖÜ]

#text(font: "New Computer Modern", style: "italic")[New Computer Modern italic]

#text(font: "Libertinus Serif", weight: "bold")[Libertinus bold]

#image("alpha.png", width: 4cm)
#image("gray.png", width: 2cm)
#image("photo.jpg", width: 3cm)

#rect(width: 3cm, height: 1cm, fill: gradient.linear(red, blue))

#box(fill: rgb(0, 0, 255, 50%), width: 2cm, height: 1cm)

#link("https://example.com")[a link]

#table(columns: 3, [a], [b], [c], [1], [2], [3])

$ sum_(i=1)^n i = (n(n+1))/2 $
