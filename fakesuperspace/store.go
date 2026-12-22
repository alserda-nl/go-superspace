package fakesuperspace

import (
	"encoding/json"
	"fmt"
	"math"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alserda-nl/go-superspace/models"
)

// zone is a stored zone.
type zone struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	DNSSEC bool   `json:"dnssec"`
	// The list sets Nameservers and Records to nil, which leaves them out of its JSON.
	Nameservers []string        `json:"nameservers,omitzero"`
	Account     models.Account  `json:"account"`
	Records     []*storedRecord `json:"records,omitzero"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// storedRecord is a stored record.
type storedRecord struct {
	ID   string            `json:"id"`
	Type models.RecordType `json:"record_type"`
	// Name and Comment can be null, which models.Record cannot hold.
	Name      *string         `json:"name"`
	Value     string          `json:"value"`
	TTL       int             `json:"ttl"`
	Priority  *int            `json:"priority"`
	Weight    *int            `json:"weight"`
	Port      *int            `json:"port"`
	Flags     *int            `json:"flags"`
	Tag       *string         `json:"record_tag"`
	Comment   *string         `json:"comment"`
	Site      json.RawMessage `json:"site"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	locked    bool
}

// newID returns the next ID, which starts with kind; the caller holds the lock.
func (s *Server) newID(kind string) string {
	s.ids++

	return fmt.Sprintf("%s-0000-4000-8000-%012x", kind, s.ids)
}

// zone returns the zone with this ID, or nil; the caller holds the lock.
func (s *Server) zone(id string) *zone {
	i := slices.IndexFunc(s.zones, func(z *zone) bool {
		return z.ID == id
	})
	if i < 0 {
		return nil
	}

	return s.zones[i]
}

// record returns a zone and its record with these IDs, or nils; the caller holds the lock.
func (s *Server) record(zoneID, recordID string) (*zone, *storedRecord) {
	owner := s.zone(zoneID)
	if owner == nil {
		return nil, nil
	}

	i := slices.IndexFunc(owner.Records, func(r *storedRecord) bool {
		return r.ID == recordID
	})
	if i < 0 {
		return nil, nil
	}

	return owner, owner.Records[i]
}

// aliasClash reports whether added would put a CNAME and another type on one name.
// The fake refuses this for every type.
func (z *zone) aliasClash(added *storedRecord) bool {
	return added.Name != nil && slices.ContainsFunc(z.Records, func(other *storedRecord) bool {
		return other.Name != nil && *other.Name == *added.Name &&
			(other.Type == models.TypeCNAME) != (added.Type == models.TypeCNAME)
	})
}

// newRecord returns the record a create makes in z, or the texts and code of its refusal.
// The fake puts the record type's text first, then the TTL's, the value's and any other.
func newRecord(z *zone, fields map[string]any) (*storedRecord, []string, string) {
	added := &storedRecord{
		TTL:  14400,
		Name: storedName(z.Name, fields["name"]),
	}

	problems, code := added.setType(fields["record_type"])
	problems = append(problems, added.apply(fields, func(string) bool {
		return true
	})...)

	tooLong := func(label string) bool {
		return len(label) > 63
	}
	if added.Name != nil && slices.ContainsFunc(strings.Split(*added.Name, "."), tooLong) {
		problems = append(problems, "The domain name is not valid\r")
	}
	if added.Type.Creatable() && z.aliasClash(added) {
		problems = append(problems, "The record with the same name already exists.\r")
	}

	return added, problems, code
}

// storedName returns the name as the API stores it in the zone, or nil without one.
func storedName(zoneName string, sent any) *string {
	name, ok := sent.(string)
	if !ok {
		return nil
	}

	switch {
	case name == "@" || name == "":
		name = zoneName
	case strings.HasSuffix(name, "."+zoneName+"."):
		name = strings.TrimSuffix(name, "."+zoneName+".") + "."
	default:
		name = strings.TrimSuffix(name, "."+zoneName)
	}

	return &name
}

// setType takes the type of a new record; what is not a number leaves it an A record.
func (r *storedRecord) setType(sent any) ([]string, string) {
	if sent == nil {
		return nil, ""
	}

	number, ok := integer(sent)
	if !ok {
		return []string{"Record type is not a number"}, ""
	}

	r.Type = models.RecordType(number)

	switch {
	case r.Type.Creatable():
		return nil, ""
	case slices.Contains([]models.RecordType{models.TypeRedirect, models.TypePullZone, models.TypePTR, models.TypeScript, 16}, r.Type):
		return []string{"This record type cannot be created here. Contact support if you need it."}, "record_type_not_allowed"
	default:
		return []string{"Unknown record type\r"}, ""
	}
}

// change applies the fields sent to r, or returns what refuses them and leaves r as it was.
func (r *storedRecord) change(fields map[string]any) []string {
	draft := *r
	problems := draft.apply(fields, func(field string) bool {
		_, sent := fields[field]
		return sent
	})

	if len(problems) == 0 && !reflect.DeepEqual(*r, draft) {
		draft.UpdatedAt = time.Now().UTC()
		*r = draft
	}

	return problems
}

// apply sets on r what fields holds and returns what is wrong with the fields that checks names.
func (r *storedRecord) apply(fields map[string]any, checks func(string) bool) []string {
	if comment, ok := fields["comment"].(string); ok {
		r.Comment = &comment
	}

	problems := r.setTTL(fields["ttl"])
	r.setOptional(fields)

	_, priority := fields["priority"]
	service := r.Type == models.TypeSVCB || r.Type == models.TypeHTTPS
	if checks("value") || (priority && service) {
		problems = append(problems, r.setValue(fields)...)
	}

	return append(problems, r.missing(checks)...)
}

// setTTL takes the TTL when one is sent; the text for one that is not a number is the fake's own.
func (r *storedRecord) setTTL(sent any) []string {
	if sent == nil {
		return nil
	}

	ttl, ok := integer(sent)
	switch {
	case !ok:
		return []string{"Ttl is not a number"}
	case ttl < 30:
		return []string{"Ttl must be greater than 29"}
	case ttl > 604799:
		return []string{"Ttl must be less than 604800"}
	}

	r.TTL = ttl

	return nil
}

// setOptional takes the fields that only some types have; what has the wrong form becomes null.
func (r *storedRecord) setOptional(fields map[string]any) {
	for name, field := range map[string]**int{"priority": &r.Priority, "weight": &r.Weight, "port": &r.Port, "flags": &r.Flags} {
		if sent, present := fields[name]; present {
			*field = nil
			if number, ok := integer(sent); ok {
				*field = &number
			}
		}
	}

	if sent, present := fields["record_tag"]; present {
		r.Tag = nil
		if tag, ok := sent.(string); ok {
			r.Tag = &tag
		}
	}
}

// setValue tidies and checks the value sent, or the stored one when none is.
func (r *storedRecord) setValue(fields map[string]any) []string {
	value := r.Value
	if sent, present := fields["value"]; present {
		value, _ = sent.(string)
	}

	if r.Type == models.TypeTXT {
		value = tidyText(value)
	}
	if strings.TrimSpace(value) == "" {
		return []string{"Value can't be blank"}
	}

	_, priority := fields["priority"]
	tidied, problem := r.tidyValue(value, priority)
	if problem != "" {
		return []string{problem}
	}

	r.Value = tidied

	return nil
}

// tidyValue returns a value that is not blank as the API stores it, or why it refuses it.
func (r *storedRecord) tidyValue(value string, sentPriority bool) (string, string) {
	switch r.Type {
	case models.TypeA:
		if address, err := netip.ParseAddr(value); err != nil || !address.Is4() {
			return "", "Value is not a valid ip address"
		}
	case models.TypeAAAA:
		if address, err := netip.ParseAddr(value); err != nil || !address.Is6() {
			return "", "Value is not a valid ipv6 address"
		}
	case models.TypeCNAME, models.TypeNS:
		return tidyHost(value, false)
	case models.TypeMX, models.TypeSRV:
		return tidyHost(value, true)
	case models.TypeTLSA:
		return strings.ToLower(strings.Join(strings.Fields(value), " ")), ""
	case models.TypeSVCB, models.TypeHTTPS:
		return r.tidyService(value, sentPriority), ""
	}

	return value, ""
}

// tidyText drops the white space at the ends of a TXT value and the quotes around it.
func tidyText(value string) string {
	value = strings.Trim(value, " \t\r\n")
	if len(value) >= 2 && strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
		return value[1 : len(value)-1]
	}

	return value
}

// tidyHost drops one final dot and refuses a name of one label; "." alone passes where root says so.
// For CNAME and NS, which no case covers, the fake treats "." as a name of one label.
func tidyHost(value string, root bool) (string, string) {
	if value == "." && root {
		return value, ""
	}

	host := value
	if value != "." {
		host = strings.TrimSuffix(value, ".")
	}
	if host == "." || !strings.Contains(host, ".") {
		return "", fmt.Sprintf("%s is not a valid hostname.\r", host)
	}

	return host, ""
}

// tidyService keeps the number in front of an SVCB or HTTPS value and the priority the same.
// A priority that is sent replaces the number in front.
func (r *storedRecord) tidyService(value string, sentPriority bool) string {
	first, rest, _ := strings.Cut(value, " ")
	number, err := strconv.Atoi(first)
	inFront := err == nil

	if r.Priority != nil && (sentPriority || !inFront) {
		if inFront {
			value = rest
		}

		return fmt.Sprintf("%d %s", *r.Priority, value)
	}
	if inFront {
		r.Priority = &number
	}

	return value
}

// missing returns what is wrong with the fields the type requires, among those that checks names.
func (r *storedRecord) missing(checks func(string) bool) []string {
	var problems []string
	refuse := func(field string, refused bool, text string) {
		if checks(field) && refused {
			problems = append(problems, text)
		}
	}

	switch r.Type {
	case models.TypeMX:
		refuse("priority", r.Priority == nil, "Priority is not a number")
	case models.TypeSRV:
		refuse("priority", r.Priority == nil, "Priority is not a number")
		refuse("weight", r.Weight == nil, "Weight is not a number")
		refuse("weight", r.Weight != nil && *r.Weight > 100, "Weight must be less than 101")
		refuse("port", r.Port == nil, "Port is not a number")
	case models.TypeCAA:
		refuse("flags", r.Flags == nil, "Flags is not a number")
		refuse("record_tag", r.Tag == nil || *r.Tag == "", "Record tag can't be blank")
	}

	return problems
}

// integer returns a decoded JSON value that is a whole number.
func integer(sent any) (int, bool) {
	number, ok := sent.(float64)
	if !ok || number != math.Trunc(number) {
		return 0, false
	}

	return int(number), true
}
