package lookup

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type connection struct{ URL, User, Password string }

func odataConfig(secret string) (connection, error) {
	var c connection
	if json.Unmarshal([]byte(secret), &c) != nil || c.User == "" || c.Password == "" {
		return c, ErrInvalid
	}
	u, err := url.Parse(c.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasSuffix(strings.TrimSuffix(u.Path, "/"), "/odata/standard.odata") {
		return c, ErrInvalid
	}
	return c, nil
}

// The standard 1C publication exposes the three scoping properties as strings.
// Even if the service ignores a filter, the record must pass format's exact checks.
func (t *Tool) odata(ctx context.Context, keys []string, transport http.RoundTripper) ([]string, error) {
	c, err := odataConfig(t.secret)
	if err != nil {
		return nil, err
	}
	cols := t.columns()
	var conditions []string
	for i, key := range keys {
		conditions = append(conditions, cols[i]+" eq '"+strings.ReplaceAll(key, "'", "''")+"'")
	}
	params := url.Values{"$select": {strings.Join(cols, ",")}, "$top": {"2"}, "$filter": {strings.Join(conditions, " and ")}, "$format": {"json"}}
	target := strings.TrimSuffix(c.URL, "/") + "/" + url.PathEscape(t.spec.Table) + "?" + strings.ReplaceAll(params.Encode(), "+", "%20")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, ErrUnavailable
	}
	req.SetBasicAuth(c.User, c.Password)
	req.Header.Set("Accept", "application/json")
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 32769))
	if err != nil || len(data) > 32768 {
		return nil, ErrUnavailable
	}
	var payload struct {
		Value  []map[string]any `json:"value"`
		Next   string           `json:"odata.nextLink"`
		NextV4 string           `json:"@odata.nextLink"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	if decoder.Decode(&payload) != nil || decoder.Decode(new(any)) != io.EOF || payload.Value == nil {
		return nil, ErrUnavailable
	}
	if len(payload.Value) != 1 || payload.Next != "" || payload.NextV4 != "" {
		return nil, ErrMissing
	}
	values := make([]string, len(cols))
	for i, n := range cols {
		v, ok := payload.Value[0][n]
		if !ok {
			return nil, ErrUnavailable
		}
		switch x := v.(type) {
		case nil:
		case string:
			values[i] = x
		case json.Number:
			values[i] = x.String()
		default:
			return nil, ErrUnavailable
		}
	}
	return values, nil
}
