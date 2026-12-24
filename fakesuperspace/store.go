package fakesuperspace

import (
	"fmt"
	"maps"
	"math"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alserda-nl/go-superspace/models"
	"github.com/alserda-nl/go-superspace/normalize"
)

// zone is a zone as the API's JSON shows it.
type zone struct {
	models.Zone

	// The list sets Nameservers and Records to nil, which leaves them out of its JSON.
	Nameservers []string        `json:"nameservers,omitzero"`
	Records     []*storedRecord `json:"records,omitzero"`
}

// storedRecord is a record as the API's JSON shows it, and whether a redirect locks it.
type storedRecord struct {
	models.Record

	// Name and Comment can be null, which models.Record cannot hold.
	Name    *string `json:"name"`
	Comment *string `json:"comment"`
	locked  bool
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
// The API refuses a CNAME beside an A or a TXT. Refusing it beside every other type, and
// comparing the names exactly as stored, are the fake's own rules.
func (z *zone) aliasClash(added *storedRecord) bool {
	return added.Name != nil && slices.ContainsFunc(z.Records, func(other *storedRecord) bool {
		return other.Name != nil && *other.Name == *added.Name &&
			(other.Type == models.TypeCNAME) != (added.Type == models.TypeCNAME)
	})
}

// holdsAddress reports whether an A record is on this name.
func (z *zone) holdsAddress(name *string) bool {
	return name != nil && slices.ContainsFunc(z.Records, func(other *storedRecord) bool {
		return other.Name != nil && *other.Name == *name && other.Type == models.TypeA
	})
}

// newRecord returns the record a create makes in z, or the texts and code of its refusal.
// The order of the texts is the fake's own rule: the record type's first, then the TTL's, the value's and any other.
func newRecord(z *zone, sent map[string]any) (*storedRecord, []string, string) {
	added := &storedRecord{Name: storedName(z.Name, sent["name"])}
	// The API's TTL for a record created without one.
	added.TTL = 14400

	// A create checks every field its type needs, so one that is not sent counts as sent empty.
	fields := maps.Clone(sent)
	for _, field := range []string{"value", "priority", "weight", "port", "flags", "record_tag"} {
		if _, present := fields[field]; !present {
			fields[field] = nil
		}
	}

	problems, code := added.setType(fields["record_type"])
	// The API looks at a Flatten's name before its type. Looking only at an A record is the fake's own rule.
	clash := added.Type == models.TypeFlatten && z.holdsAddress(added.Name)
	if clash {
		problems = nil
	}
	problems = append(problems, added.apply(fields)...)

	tooLong := func(label string) bool {
		return len(label) > 63
	}
	// Some of the API's texts end in a carriage return.
	if added.Name != nil && slices.ContainsFunc(strings.Split(*added.Name, "."), tooLong) {
		problems = append(problems, "The domain name is not valid\r")
	}
	// Answering for the type alone for any other type that cannot be created is the fake's own rule.
	if clash || added.Type.Creatable() && z.aliasClash(added) {
		problems = append(problems, "The record with the same name already exists.\r")
	}

	return added, problems, code
}

// storedName returns the name as the API stores it in the zone, or nil without one.
// Cutting the zone's name only when it is written in the same capitals, and only once, are the fake's own rules.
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
	// The API lets no client create these types; 16 has no name in models.
	case slices.Contains([]models.RecordType{models.TypeRedirect, models.TypePullZone, models.TypePTR, models.TypeScript, 16}, r.Type):
		return []string{"This record type cannot be created here. Contact support if you need it."}, "record_type_not_allowed"
	// The API calls Flatten unknown; answering so for every other number is the fake's own rule.
	default:
		return []string{"Unknown record type\r"}, ""
	}
}

// change applies the fields sent to r, or returns what refuses them and leaves r as it was.
// A name or a type in fields is ignored. Checking only the fields sent is the fake's own rule.
// So is the 202 for a change of only a field the fake does not know; one without any field is a 400, as the API's.
func (r *storedRecord) change(fields map[string]any) []string {
	draft := *r
	problems := draft.apply(fields)

	if len(problems) == 0 && !reflect.DeepEqual(*r, draft) {
		draft.UpdatedAt = time.Now().UTC()
		*r = draft
	}

	return problems
}

// apply sets on r the fields that are sent, and returns what is wrong with them.
func (r *storedRecord) apply(fields map[string]any) []string {
	// Null empties the comment; doing so for one that is not text is the fake's own rule.
	if sent, present := fields["comment"]; present {
		r.Comment = nil
		if comment, ok := sent.(string); ok {
			r.Comment = &comment
		}
	}

	problems := r.setTTL(fields["ttl"])
	r.setOptional(fields)

	_, value := fields["value"]
	_, priority := fields["priority"]
	service := r.Type == models.TypeSVCB || r.Type == models.TypeHTTPS
	// A priority sent alone changes the number in front of an SVCB or HTTPS value; null leaves it: the fake's own rule.
	if value || (priority && service) {
		problems = append(problems, r.setValue(fields)...)
	}

	return append(problems, r.checkRequired(fields)...)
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

// setOptional takes the fields that only some types have.
// Storing null for one sent in another form, such as a number as text, is the fake's own rule.
func (r *storedRecord) setOptional(fields map[string]any) {
	r.Priority = optional(fields, "priority", r.Priority)
	r.Weight = optional(fields, "weight", r.Weight)
	r.Port = optional(fields, "port", r.Port)
	r.Flags = optional(fields, "flags", r.Flags)

	if sent, present := fields["record_tag"]; present {
		r.Tag = nil
		if tag, ok := sent.(string); ok {
			r.Tag = &tag
		}
	}
}

// optional returns the whole number sent under name, nil for anything else sent, and stored when nothing is.
func optional(fields map[string]any, name string, stored *int) *int {
	sent, present := fields[name]
	if !present {
		return stored
	}

	number, ok := integer(sent)
	if !ok {
		return nil
	}

	return &number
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

	if r.Type == models.TypeSVCB || r.Type == models.TypeHTTPS {
		_, sentValue := fields["value"]
		_, sentPriority := fields["priority"]
		// Refusing this for a change is the fake's own rule; the API's answer is known for a create.
		if number, ok := numberInFront(value); ok && sentValue && sentPriority && r.Priority != nil && *r.Priority != number {
			return []string{fmt.Sprintf("Value priority in value (%d) conflicts with priority (%d)", number, *r.Priority)}
		}
		value, r.Priority = tidyService(value, r.Priority, sentPriority && !sentValue)
		r.Value = normalize.Value(r.Type, value)

		return nil
	}

	if r.Type == models.TypeTLSA {
		if problems := checkTLSA(value); len(problems) > 0 {
			return problems
		}
	}

	tidied, problem := tidyValue(r.Type, value)
	if problem != "" {
		return []string{problem}
	}

	r.Value = tidied

	return nil
}

// checkTLSA returns what is wrong with a TLSA value: usage, selector, matching type and data.
func checkTLSA(value string) []string {
	parts := strings.Fields(value)
	// Refusing more than four parts as it does fewer is the fake's own rule.
	if len(parts) != 4 {
		return []string{"Value must be usage selector matching-type certificate-data, e.g. 3 1 1 <hex>"}
	}

	var problems []string
	within := func(part string, highest int, text string) {
		if number, err := strconv.Atoi(part); err != nil || number < 0 || number > highest {
			problems = append(problems, text)
		}
	}
	within(parts[0], 3, "Value usage must be 0-3")
	within(parts[1], 1, "Value selector must be 0-1")
	within(parts[2], 2, "Value matching type must be 0-2")

	// The length for matching type 2, a data text next to a usage, selector or matching-type text, and refusing
	// non-hexadecimal data under matching types 0 and 2 are the fake's own rules.
	length := map[string]int{"1": 64, "2": 128}[parts[2]]
	switch {
	case strings.Trim(parts[3], "0123456789abcdefABCDEF") != "":
		problems = append(problems, "Value certificate data must be hexadecimal")
	case length != 0 && len(parts[3]) != length:
		problems = append(problems, fmt.Sprintf("Value certificate data must be %d hex characters for matching type %s", length, parts[2]))
	}

	return problems
}

// tidyValue returns a value that is not blank as the API stores it, or why it refuses it.
func tidyValue(recordType models.RecordType, value string) (string, string) {
	switch recordType {
	case models.TypeA:
		if address, err := netip.ParseAddr(value); err != nil || !address.Is4() {
			return "", "Value is not a valid ip address"
		}
	case models.TypeAAAA:
		if address, err := netip.ParseAddr(value); err != nil || !address.Is6() || address.Zone() != "" {
			return "", "Value is not a valid ipv6 address"
		}
	case models.TypeMX, models.TypeSRV:
		// "." alone stands for no host.
		if value == "." {
			return value, ""
		}

		return tidyHost(value)
	case models.TypeCNAME, models.TypeNS:
		return tidyHost(value)
	case models.TypeTLSA:
		return strings.ToLower(strings.Join(strings.Fields(value), " ")), ""
	}

	return value, ""
}

// tidyText drops the white space at the ends of a TXT value and the quotes around it.
// Dropping the white space first, and one pair of quotes only, is the fake's own rule.
func tidyText(value string) string {
	value = strings.Trim(value, " \t\r\n")
	if len(value) >= 2 && strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
		return value[1 : len(value)-1]
	}

	return value
}

// tidyHost drops one final dot and refuses a name of one label.
// Refusing "." so for a CNAME or an NS is the fake's own rule.
func tidyHost(value string) (string, string) {
	host := value
	if value != "." {
		host = strings.TrimSuffix(value, ".")
	}
	if host == "." || !strings.Contains(host, ".") {
		return "", fmt.Sprintf("%s is not a valid hostname.\r", host)
	}

	return host, ""
}

// numberInFront returns the number an SVCB or HTTPS value starts with, if it has one.
func numberInFront(value string) (int, bool) {
	first, _, _ := strings.Cut(value, " ")
	number, err := strconv.Atoi(first)

	return number, err == nil
}

// tidyService returns an SVCB or HTTPS value with its number in front, and that number as the priority.
// A priority goes in front of a value sent without a number, and replaces the number when sent alone.
// A value with neither stays as it is: the fake's own rule.
func tidyService(value string, priority *int, priorityAlone bool) (string, *int) {
	number, inFront := numberInFront(value)
	_, rest, _ := strings.Cut(value, " ")

	switch {
	case priority != nil && inFront && priorityAlone:
		return fmt.Sprintf("%d %s", *priority, rest), priority
	case priority != nil && !inFront:
		return fmt.Sprintf("%d %s", *priority, value), priority
	case inFront:
		return value, &number
	default:
		return value, priority
	}
}

// checkRequired returns what is wrong with the fields r's type needs, among those that are sent.
func (r *storedRecord) checkRequired(fields map[string]any) []string {
	var problems []string
	add := func(field string, wrong bool, text string) {
		if _, sent := fields[field]; sent && wrong {
			problems = append(problems, text)
		}
	}
	// A priority and a port are numbers of 16 bits. Accepting an SVCB or HTTPS number in front of the value, or
	// priority, outside that range is the fake's own rule.
	addBounds := func(field string, number *int, name string) {
		add(field, number != nil && *number < 0, fmt.Sprintf("%s must be greater than or equal to 0", name))
		add(field, number != nil && *number > math.MaxUint16, fmt.Sprintf("%s must be less than 65536", name))
	}

	switch r.Type {
	case models.TypeMX:
		add("priority", r.Priority == nil, "Priority is not a number")
		addBounds("priority", r.Priority, "Priority")
	case models.TypeSRV:
		add("priority", r.Priority == nil, "Priority is not a number")
		addBounds("priority", r.Priority, "Priority")
		add("weight", r.Weight == nil, "Weight is not a number")
		add("weight", r.Weight != nil && *r.Weight < 0, "Weight must be greater than or equal to 0")
		add("weight", r.Weight != nil && *r.Weight > 100, "Weight must be less than 101")
		add("port", r.Port == nil, "Port is not a number")
		// Refusing a port below zero is the fake's own rule.
		addBounds("port", r.Port, "Port")
	case models.TypeCAA:
		add("flags", r.Flags == nil, "Flags is not a number")
		add("flags", r.Flags != nil && *r.Flags < 0, "Flags must be greater than or equal to 0")
		add("record_tag", r.Tag == nil || strings.TrimSpace(*r.Tag) == "", "Record tag can't be blank")
	}

	return problems
}

// integer returns a decoded JSON value that is a whole number, held within what a float keeps exact.
func integer(sent any) (int, bool) {
	number, ok := sent.(float64)
	if !ok || number != math.Trunc(number) {
		return 0, false
	}

	const exact = 1 << 53

	return int(max(-exact, min(exact, number))), true
}
