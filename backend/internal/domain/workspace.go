package domain

type WorkspaceScope struct {
	Area, Profile, Application, Query string
	DisableArbeitsagentur             bool
	SearchDefaults                    bool
	JobSource                         string
}
