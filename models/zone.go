package models

import "time"

// Zone is a DNS zone. Reading one zone fills Nameservers and Records; the list leaves them empty.
type Zone struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	DNSSEC      bool      `json:"dnssec"`
	Nameservers []string  `json:"nameservers"`
	Account     Account   `json:"account"`
	Records     []Record  `json:"records"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Account is the account a zone belongs to.
type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
