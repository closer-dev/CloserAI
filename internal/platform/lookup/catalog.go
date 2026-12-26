// Package lookup compiles a trusted deployment manifest into bounded read tools.
// The chat supplies only an optional reference. No query language crosses that boundary.
package lookup

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

type Spec struct {
	Tenant     uuid.UUID `json:"tenant"`
	Bot        uuid.UUID `json:"bot"`
	Code       string    `json:"code"`
	Title      string    `json:"title"`
	Phrases    []string  `json:"phrases"`
	Driver     string    `json:"driver"`
	Source     string    `json:"source"`
	Schema     string    `json:"schema,omitempty"`
	Table      string    `json:"table"`
	Customer   string    `json:"customer"`
	Scope      string    `json:"scope"`
	ScopeValue string    `json:"scope_value"`
	Reference  string    `json:"reference,omitempty"`
	Fields     []string  `json:"fields"`
}

type Tool struct {
	spec    Spec
	secret  string
	hash    string
	profile string
	slots   chan struct{}
}
type Catalog map[uuid.UUID][]*Tool

type Description struct {
	Code      string   `json:"code"`
	Title     string   `json:"title"`
	Driver    string   `json:"driver"`
	Fields    []string `json:"fields"`
	Phrases   []string `json:"phrases"`
	Reference bool     `json:"reference"`
}

var labels = map[string]string{
	"status": "Статус", "статус": "Статус", "статусзаказа": "Статус",
	"tracking": "Трек-номер", "трекномер": "Трек-номер", "expected": "Ожидается", "датадоставки": "Дата доставки",
	"amount": "Сумма", "сумма": "Сумма", "суммадокумента": "Сумма", "currency": "Валюта", "валюта": "Валюта",
	"points": "Баллы", "баллы": "Баллы", "balance": "Баланс", "баланс": "Баланс",
	"date": "Дата", "дата": "Дата", "quantity": "Количество", "количество": "Количество",
	"number": "Номер", "номер": "Номер", "price": "Цена", "цена": "Цена", "updated_at": "Обновлено",
}
var (
	id             = regexp.MustCompile(`^[\pL_][\pL_0-9]{0,62}$`)
	code           = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	source         = regexp.MustCompile(`^CLOSER_SOURCE_[A-Z0-9_]{1,48}$`)
	ref            = regexp.MustCompile(`^[\pL0-9][\pL0-9_-]{0,47}$`)
	privateName    = regexp.MustCompile(`(?i)паспорт|сотрудник|employee|passport|password|пароль|secret|кадры|персонал|staff|salary|зарплат|снилс`)
	ErrInvalid     = errors.New("invalid data tool configuration")
	ErrUnavailable = errors.New("source unavailable")
	ErrMissing     = errors.New("no unique record")
)

func (t *Tool) Description() Description {
	s := t.spec
	d := Description{Code: s.Code, Title: s.Title, Driver: s.Driver, Phrases: s.Phrases, Reference: s.Reference != ""}
	for _, f := range s.Fields {
		d.Fields = append(d.Fields, labels[strings.ToLower(f)])
	}
	return d
}
func (t *Tool) Fingerprint() string { return t.hash }
func (t *Tool) Profile() string     { return t.profile }
func (t *Tool) Tenant() uuid.UUID   { return t.spec.Tenant }

func Load(path string) (Catalog, error) {
	catalog := Catalog{}
	if path == "" {
		return catalog, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, ErrInvalid
	}
	var specs []Spec
	dec := json.NewDecoder(file)
	dec.DisallowUnknownFields()
	if dec.Decode(&specs) != nil || dec.Decode(new(any)) != io.EOF || specs == nil {
		return nil, ErrInvalid
	}
	for i, s := range specs {
		t, err := compile(s, os.Getenv(s.Source))
		if err != nil {
			return nil, fmt.Errorf("tool %d: %w", i+1, ErrInvalid)
		}
		for _, other := range catalog[s.Bot] {
			if other.spec.Code == s.Code || other.Tenant() != s.Tenant {
				return nil, ErrInvalid
			}
			for _, p := range s.Phrases {
				for _, q := range other.spec.Phrases {
					if normalize(p) == normalize(q) {
						return nil, ErrInvalid
					}
				}
			}
		}
		catalog[s.Bot] = append(catalog[s.Bot], t)
	}
	return catalog, nil
}

func compile(s Spec, secret string) (*Tool, error) {
	if s.Tenant == uuid.Nil || s.Bot == uuid.Nil || !code.MatchString(s.Code) || !source.MatchString(s.Source) || secret == "" ||
		!validText(s.Title, 64) || len(s.Fields) < 1 || len(s.Fields) > 6 || len(s.Phrases) < 1 || len(s.Phrases) > 12 || !ref.MatchString(s.ScopeValue) {
		return nil, ErrInvalid
	}
	for _, p := range s.Phrases {
		if !validText(p, 96) || len(strings.Fields(p)) < 2 || strings.ContainsAny(p, "/?!") {
			return nil, ErrInvalid
		}
	}
	if !identifier(s.Table) || privateName.MatchString(s.Table) || s.Schema != "" && (!identifier(s.Schema) || privateName.MatchString(s.Schema)) {
		return nil, ErrInvalid
	}
	cols := []string{s.Customer, s.Scope}
	if s.Reference != "" {
		cols = append(cols, s.Reference)
	}
	for _, f := range s.Fields {
		if labels[strings.ToLower(f)] == "" {
			return nil, ErrInvalid
		}
	}
	seen := map[string]bool{}
	for _, n := range append(cols, s.Fields...) {
		key := strings.ToLower(n)
		if !identifier(n) || seen[key] || privateName.MatchString(n) {
			return nil, ErrInvalid
		}
		seen[key] = true
	}
	switch s.Driver {
	case "postgres", "mysql", "mariadb", "sqlserver":
		if s.Schema == "" {
			return nil, ErrInvalid
		}
	case "sqlite":
		if s.Schema != "" || !strings.HasPrefix(secret, "/") {
			return nil, ErrInvalid
		}
	case "1c":
		if s.Schema != "" {
			return nil, ErrInvalid
		}
		if _, err := odataConfig(secret); err != nil {
			return nil, ErrInvalid
		}
	default:
		return nil, ErrInvalid
	}
	data, _ := json.Marshal(s)
	return &Tool{spec: s, profile: uuid.NewString(), secret: secret, hash: fmt.Sprintf("%x", sha256.Sum256(append(data, secret...))), slots: make(chan struct{}, 4)}, nil
}
func identifier(s string) bool { return len(s) <= 63 && id.MatchString(s) }
func validText(s string, n int) bool {
	return strings.TrimSpace(s) != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= n && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}
func normalize(s string) string {
	return strings.ToLower(strings.TrimRight(strings.Join(strings.Fields(s), " "), "?!.,"))
}

// Match requires a complete configured phrase or an explicit command.
// A missing or malformed reference never degrades to a list query.
func (t *Tool) Match(text string) (string, bool) {
	words := strings.Fields(strings.TrimRight(strings.TrimSpace(text), "?!.,"))
	if len(words) == 0 {
		return "", false
	}
	first, _, _ := strings.Cut(strings.ToLower(words[0]), "@")
	if first == "/lookup" {
		if len(words) < 2 || words[1] != t.spec.Code {
			return "", false
		}
		return strings.Join(words[2:], " "), true
	}
	// Check the configured phrase before removing polite introductions.
	for len(words) > 0 {
		longest := 0
		for _, phrase := range t.spec.Phrases {
			n := len(strings.Fields(phrase))
			if n > longest && n <= len(words) && normalize(strings.Join(words[:n], " ")) == normalize(phrase) {
				longest = n
			}
		}
		if longest > 0 {
			tail := words[longest:]
			if len(tail) > 0 && normalize(tail[len(tail)-1]) == "пожалуйста" {
				tail = tail[:len(tail)-1]
			}
			return strings.TrimSuffix(strings.TrimLeft(strings.Join(tail, " "), "№# "), ","), true
		}
		switch normalize(words[0]) {
		case "привет", "здравствуйте", "скажите", "подскажите", "пожалуйста", "покажите":
			words = words[1:]
		default:
			return "", false
		}
	}
	return "", false
}

func (t *Tool) ValidReference(value string) bool {
	if t.spec.Reference == "" {
		return value == ""
	}
	return ref.MatchString(value)
}

func (t *Tool) Read(ctx context.Context, customer int64, value string) (string, error) {
	if customer <= 0 || !t.ValidReference(value) {
		return "", ErrMissing
	}
	select {
	case t.slots <- struct{}{}:
		defer func() { <-t.slots }()
	default:
		return "", ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	keys := []string{fmt.Sprint(customer), t.spec.ScopeValue}
	if value != "" {
		keys = append(keys, value)
	}
	var row []string
	var err error
	if t.spec.Driver == "1c" {
		row, err = t.odata(ctx, keys, nil)
	} else {
		row, err = t.query(ctx, keys)
	}
	if err != nil {
		if errors.Is(err, ErrMissing) {
			return "", ErrMissing
		}
		return "", ErrUnavailable
	}
	return t.format(keys, row)
}
func (t *Tool) columns() []string {
	s := t.spec
	cols := []string{s.Customer, s.Scope}
	if s.Reference != "" {
		cols = append(cols, s.Reference)
	}
	return append(cols, s.Fields...)
}
func (t *Tool) format(keys, row []string) (string, error) {
	if len(row) != len(keys)+len(t.spec.Fields) {
		return "", ErrMissing
	}
	// Repeat exact comparisons even with case-insensitive or coercing databases.
	for i, k := range keys {
		if row[i] != k {
			return "", ErrMissing
		}
	}
	lines := []string{t.spec.Title}
	for i, v := range row[len(keys):] {
		if v == "" {
			continue
		}
		if !validText(v, 96) {
			return "", ErrUnavailable
		}
		lines = append(lines, labels[strings.ToLower(t.spec.Fields[i])]+": "+v)
	}
	if len(lines) == 1 {
		return "", ErrMissing
	}
	return strings.Join(lines, "\n"), nil
}

// Select restricts output columns without changing the owner/scope predicates
// or creating a second concurrency budget for the same source.
func (t *Tool) Select(indices []int32) (*Tool, error) {
	if len(indices) == 0 {
		return nil, ErrInvalid
	}
	copy := *t
	copy.spec.Fields = nil
	seen := map[int32]bool{}
	for _, i := range indices {
		if i < 0 || int(i) >= len(t.spec.Fields) || seen[i] {
			return nil, ErrInvalid
		}
		seen[i] = true
		copy.spec.Fields = append(copy.spec.Fields, t.spec.Fields[i])
	}
	return &copy, nil
}
