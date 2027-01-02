// SPDX-License-Identifier: Apache-2.0

package funcache

import (
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
)

func TestParseRefusesWhatIsNotForPeople(t *testing.T) {
	for _, x := range []struct {
		text  string
		group bool
		want  string
	}{
		{"[cache]\ncompress = \"auto\"", false, ""},
		{"[cache]\nlocal_size = \"1GB\"", false, "cache.local_size is set by the operator"},
		{"[[group]]\nname = \"x\"", false, "group is set by the operator"},
		{"[admin]\ntoken = \"x\"", false, "could read it"},
		{"[fdb]\nprefix = \"x\"", false, "fdb.prefix is set"},
		{"[fdb]\ntimeout = \"1s\"", false, ""},
		{"[prefetch]\nmin_hits = 3", true, ""},
		{"listen = \"x\"", true, "listen is set"},
		// The Secret of another tenant.
		{"[prefetch]\npassword_file = \"/etc/funcache/files/other.monitor.password\"", true, "files come from Secrets"},
		{"[mirror]\nca = \"/x\"", true, "files come from Secrets"},
		{"[[list]]\npassword = \"x\"", true, "could read it"},
		{"a = [", true, "not valid TOML"},
	} {
		_, err := Parse(x.text, x.group)
		if x.want == "" && err != nil || x.want != "" && (err == nil || !strings.Contains(err.Error(), x.want)) {
			t.Errorf("%q: %v, want %q", x.text, err, x.want)
		}
	}
}

func TestHosts(t *testing.T) {
	got, err := Hosts(v1.PostgreSQL, []string{"a", " b:1 ", "[::1]", "[::1]:2", ""})
	if err != nil || strings.Join(got, " ") != "a:5432 b:1 [::1]:5432 [::1]:2" {
		t.Error(got, err)
	}
	for _, bad := range [][]string{nil, {""}, {"user:pw@host"}, {"/var/run/x.sock"}} {
		if got, err := Hosts(v1.MySQL, bad); err == nil {
			t.Error(bad, got)
		}
	}
}

// The admin interface with TLS: a token only goes to who has the certificate that we know, or one that our authority signed.
func TestWhoGetsTheToken(t *testing.T) {
	asked := 0
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.Header.Get("Authorization") != "Bearer r" {
			w.WriteHeader(401)
		}
		_, _ = w.Write([]byte(`{"version":"1","config":{"applied":"sha256:a","restart_needed":[]},"problems":[{"code":"NoPrimary","severity":"error","server_group":"g"}]}`))
	}))
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", AdminPort))
	if err != nil {
		t.Skip(err)
	}
	srv.Listener = l
	srv.StartTLS()
	defer srv.Close()
	good := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	s, err := NewAdmin("r", "w", good, nil).Proxy(t.Context(), "127.0.0.1")
	if err != nil || s.Version != "1" || !s.Problems[0].Error() {
		t.Fatal(s, err)
	}
	// Between two certificates, the authority decides.
	if _, err := NewAdmin("r", "w", []byte{}, good).Proxy(t.Context(), "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	asked = 0
	if _, err := NewAdmin("r", "w", []byte{}, nil).Proxy(t.Context(), "127.0.0.1"); err == nil || asked != 0 {
		t.Fatal("a stranger got the token")
	}
}
