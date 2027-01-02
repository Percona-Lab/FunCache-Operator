// SPDX-License-Identifier: Apache-2.0

package funcache

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// State is what a proxy or cache node says about itself. Only what the operator needs.
type State struct {
	Version string `json:"version"`
	Config  struct {
		// "sha256:" and the hash of the file in use, and of the one that was read last.
		Applied       string   `json:"applied"`
		Seen          string   `json:"seen"`
		Error         *string  `json:"error"`
		RestartNeeded []string `json:"restart_needed"`
		// All mistakes, from 27.1.3 on. The file may be in use without these groups.
		Errors []ConfigError `json:"errors"`
	} `json:"config"`
	ServerGroups []GroupState `json:"server_groups"`
	Problems     []Problem    `json:"problems"`
}

// ConfigError is a mistake in the settings of one group, or of none.
type ConfigError struct {
	ServerGroup *string `json:"server_group"`
	Message     string  `json:"message"`
}

type GroupState struct {
	Name    string  `json:"name"`
	Primary *string `json:"primary"`
	Changes struct {
		Enabled  bool `json:"enabled"`
		Followed bool `json:"followed"`
	} `json:"changes"`
}

// Problem has a code that keeps its meaning.
type Problem struct {
	Code        string  `json:"code"`
	Severity    string  `json:"severity"`
	ServerGroup *string `json:"server_group"`
	Message     string  `json:"message"`
}

// Error: clients get errors because of it.
func (p *Problem) Error() bool { return p.Severity == "error" }

// Admin is the way to the admin interface of the proxies of one cluster.
type Admin struct {
	// For looking, and for changes.
	ReadToken, Token string
	client           *http.Client
	scheme           string
}

var plain = &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 1, IdleConnTimeout: 2 * time.Minute}}

// NewAdmin: with a certificate, the interface has TLS, and only who has this certificate, or one that ca has signed, gets a token.
func NewAdmin(readToken, token string, crt, ca []byte) *Admin {
	a := &Admin{ReadToken: readToken, Token: token, client: plain, scheme: "http"}
	if crt == nil {
		return a
	}
	a.scheme = "https"
	// Pods are asked by their address, which is in no certificate. So compare it with what the pods were given.
	check := func(s tls.ConnectionState) error {
		leaf := s.PeerCertificates[0]
		if b, _ := pem.Decode(crt); b != nil && bytes.Equal(b.Bytes, leaf.Raw) {
			return nil
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(ca) {
			return errors.New("another certificate than in the Secret")
		}
		between := x509.NewCertPool()
		for _, c := range s.PeerCertificates[1:] {
			between.AddCert(c)
		}
		_, err := leaf.Verify(x509.VerifyOptions{Roots: pool, Intermediates: between})
		return err
	}
	a.client = &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, VerifyConnection: check}}}
	return a
}

// do gives the answer whatever its status is.
func do(ctx context.Context, c *http.Client, method, url, token string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	r, err := c.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	return r.StatusCode, b, err
}

func at(ip string, port int) string { return net.JoinHostPort(ip, strconv.Itoa(port)) }

func state(code int, b []byte, err error) (*State, error) {
	if err == nil && code != http.StatusOK {
		err = fmt.Errorf("HTTP status %d", code)
	}
	if err != nil {
		return nil, err
	}
	s := &State{}
	return s, json.Unmarshal(b, s)
}

// Proxy asks a proxy for its state.
func (a *Admin) Proxy(ctx context.Context, ip string) (*State, error) {
	return state(do(ctx, a.client, http.MethodGet, a.scheme+"://"+at(ip, AdminPort)+"/v1/state", a.ReadToken, nil))
}

// NodeState asks a cache node. Nothing confidential is there, so it needs no token.
func NodeState(ctx context.Context, ip string) (*State, error) {
	return state(do(ctx, plain, http.MethodGet, "http://"+at(ip, HealthPort)+"/v1/state", "", nil))
}

// Conflict: rules that somebody else has set.
type Conflict struct {
	Rules []string
	Why   string
}

func (c *Conflict) Error() string { return c.Why }

// Refused: FunCache does not take the rules as they are.
type Refused string

func (r Refused) Error() string { return string(r) }

// SetRules gives an owner these rules, and no others. It answers with the ids of the queries.
func (a *Admin) SetRules(ctx context.Context, ip, group, owner string, rules Table, takeOver bool) ([]string, error) {
	b, err := json.Marshal(rules)
	if err != nil {
		return nil, err
	}
	u := fmt.Sprintf("%s://%s/v1/rules/owned/%s?server_group=%s&take_over=%t", a.scheme, at(ip, AdminPort), url.PathEscape(owner), url.QueryEscape(group), takeOver)
	code, b, err := do(ctx, a.client, http.MethodPut, u, a.Token, b)
	if err != nil {
		return nil, err
	}
	var x struct {
		IDs       []string `json:"query_ids"`
		Error     string   `json:"error"`
		Conflicts []struct {
			Rule  string  `json:"rule"`
			Owner *string `json:"owner"`
		} `json:"conflicts"`
	}
	if json.Unmarshal(b, &x) != nil || x.Error == "" {
		x.Error = fmt.Sprintf("HTTP status %d: %.300s", code, b)
	}
	switch {
	case code == http.StatusOK:
		return x.IDs, nil
	case code == http.StatusConflict && len(x.Conflicts) > 0:
		c := &Conflict{Why: x.Error}
		for _, r := range x.Conflicts {
			s := r.Rule
			if r.Owner != nil {
				s += " (of " + *r.Owner + ")"
			}
			c.Rules = append(c.Rules, s)
		}
		return nil, c
	case code == http.StatusBadRequest || code == http.StatusUnprocessableEntity:
		return nil, Refused(x.Error)
	}
	return nil, errors.New(x.Error)
}
