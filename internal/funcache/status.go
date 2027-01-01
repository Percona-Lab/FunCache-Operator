// SPDX-License-Identifier: Apache-2.0

package funcache

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"
)

// Status is what a proxy says about one server group. Only what the operator needs.
type Status struct {
	ServerGroup string `json:"server_group"`
	Version     string `json:"version"`
	Backend     struct {
		Address *string `json:"address"`
		Problem *string `json:"problem"`
	} `json:"backend"`
	Servers []struct {
		Address   string  `json:"address"`
		Monitored bool    `json:"monitored"`
		Error     *string `json:"error"`
	} `json:"servers"`
	SharedState string `json:"shared_state"`
	SharedCache *struct {
		Nodes []struct {
			Address   string `json:"address"`
			Available bool   `json:"available"`
		} `json:"nodes"`
	} `json:"shared_cache"`
	Invalidation struct {
		Enabled bool    `json:"enabled"`
		Working bool    `json:"working"`
		Problem *string `json:"problem"`
	} `json:"invalidation"`
}

var client = &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 1, IdleConnTimeout: 2 * time.Minute}}

// GetStatus asks a proxy for all of its server groups.
func GetStatus(ctx context.Context, ip, token string) ([]Status, error) {
	url := "http://" + net.JoinHostPort(ip, strconv.Itoa(AdminPort)) + "/v1/status"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	r, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status of %s: %s", ip, r.Status)
	}
	return parseStatus(b)
}

// With one group, its status is the whole answer; with several, there is a list.
func parseStatus(b []byte) ([]Status, error) {
	var several struct {
		Groups []Status `json:"server_groups"`
	}
	if err := json.Unmarshal(b, &several); err != nil {
		return nil, err
	}
	if several.Groups != nil {
		return several.Groups, nil
	}
	var one Status
	err := json.Unmarshal(b, &one)
	return []Status{one}, err
}
