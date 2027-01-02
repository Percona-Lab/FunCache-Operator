// SPDX-License-Identifier: Apache-2.0

package funcache

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1 "github.com/percona-lab/funcache-operator/api/v1alpha1"
)

// Owner of the rules of a resource. Another tier on the same FoundationDB has another prefix.
func Owner(r *v1.FunCacheRules) string { return "k8s:" + r.Namespace + "/" + r.Name }

// Rules in the form of FunCache.
func Rules(r *v1.FunCacheRulesSpec) Table {
	tables, users, quotas, queries := Table{}, Table{}, Table{}, []Table{}
	for _, x := range r.Tables {
		t := Table{}
		age(t, "ttl", &x.TTL)
		age(t, "min_ttl", x.MinTTL)
		flag(t, "hard", x.Hard)
		tables[x.Name] = t
	}
	for _, x := range r.Users {
		t := Table{}
		age(t, "ttl", x.TTL)
		age(t, "min_ttl", x.MinTTL)
		text(t, "group", x.ShareGroup)
		flag(t, "ignore_comments", x.IgnoreComments)
		text(t, "in_transaction", map[string]string{"Never": "never", "UntilWrite": "until_write"}[x.InTransaction])
		users[x.Name] = t
	}
	for _, x := range r.Queries {
		t := Table{}
		text(t, "id", x.ID)
		text(t, "sql", x.SQL)
		text(t, "database", x.Database)
		age(t, "ttl", x.TTL)
		age(t, "min_ttl", x.MinTTL)
		if x.Prefetch != nil {
			t["prefetch"] = *x.Prefetch
		}
		flag(t, "blocked", x.Blocked)
		text(t, "message", x.Message)
		if x.DatabaseRunning != nil {
			t["database_running"] = *x.DatabaseRunning
		}
		age(t, "database_wait", x.DatabaseWait)
		age(t, "database_timeout", x.DatabaseTimeout)
		text(t, "note", x.Note)
		queries = append(queries, t)
	}
	for _, x := range r.UserLimits {
		t := Table{}
		limits(t, "q", &x.Limits)
		quotas[x.Name], _ = t["q"].(Table)
	}
	out := Table{"tables": tables, "users": users, "queries": queries, "user_quotas": quotas}
	limits(out, "quota", r.Limits)
	return out
}

func age(t Table, k string, d *metav1.Duration) {
	if d != nil {
		t[k] = duration(d.Duration)
	}
}

func text(t Table, k, v string) {
	if v != "" {
		t[k] = v
	}
}

func flag(t Table, k string, v bool) {
	if v {
		t[k] = true
	}
}
