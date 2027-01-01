// SPDX-License-Identifier: Apache-2.0

package funcache

import (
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

func TestStatusOfOneAndSeveralGroups(t *testing.T) {
	one, err := parseStatus([]byte(`{"server_group":"a","version":"1","backend":{"address":"x:1","problem":null}}`))
	if err != nil || len(one) != 1 || one[0].ServerGroup != "a" || *one[0].Backend.Address != "x:1" || one[0].Backend.Problem != nil {
		t.Error(one, err)
	}
	two, err := parseStatus([]byte(`{"server_groups":[{"server_group":"a"},{"server_group":"b"}]}`))
	if err != nil || len(two) != 2 || two[1].ServerGroup != "b" {
		t.Error(two, err)
	}
}
