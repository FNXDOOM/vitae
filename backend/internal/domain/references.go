package domain

import "time"

// Reference is a private profile contact. Document inclusion is a separate
// setting; a contact edit cannot change that setting or any document.
type Reference struct {
	ID       string    `json:"id"`
	Revision time.Time `json:"revision"`
	Name     string    `json:"name"`
	Relation string    `json:"relation"`
	Company  string    `json:"company"`
	Email    string    `json:"email"`
	Phone    string    `json:"phone"`
}

type ReferencePage = OrderedEntryPage[Reference]

type ReferenceCommand struct {
	Action string     `json:"action"`
	Entry  *Reference `json:"entry"`
}

type ReferenceWrite struct {
	Profile, Token, Key string
	Now                 time.Time
	Command             ReferenceCommand
}
