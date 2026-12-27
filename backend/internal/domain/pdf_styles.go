package domain

type PDFChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type PDFStyles struct {
	Themes []PDFChoice `json:"themes"`
	Fonts  []PDFChoice `json:"fonts"`
}
