package domain

type WritingSettings struct {
	Revision  string            `json:"revision"`
	Languages []string          `json:"languages"`
	Values    map[string]string `json:"values"`
}

type WritingEdit struct {
	Revision string     `json:"revision"`
	Confirm  bool       `json:"confirm"`
	Changes  JSONObject `json:"changes"`
}
