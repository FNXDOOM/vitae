package domain

type ProfileLevels struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type Workplace struct {
	Modes           []string `json:"modes"`
	RadiusKM        int      `json:"radiusKm"`
	OtherPlaces     []string `json:"otherPlaces"`
	RemoteOpenTo    string   `json:"remoteOpenTo"`
	RemoteCountries []string `json:"remoteCountries"`
	Relocate        bool     `json:"relocate"`
	RelocatePlaces  []string `json:"relocatePlaces"`
}

type ProfileTarget struct {
	ProfileID string         `json:"profileId"`
	Revision  string         `json:"revision"`
	Levels    *ProfileLevels `json:"levels"`
	Workplace Workplace      `json:"workplace"`
	Seen      bool           `json:"seen"`
}

type ProfileTargetEdit struct {
	Revision, Action string
	Levels           *ProfileLevels
	Workplace        *Workplace
}
