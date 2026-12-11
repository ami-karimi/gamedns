package database

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"hyperdns/internal/node"
	"hyperdns/internal/routing"
)

var (
	ErrNodeNotFound        = errors.New("node not found")
	ErrRouteNotFound       = errors.New("route not found")
	ErrClientRouteNotFound = errors.New("client route not found")
)

// NodeRecord is the persisted form of an exit node. AgentTokenHash and
// EnrollTokenHash are SHA-256 hex digests; the plaintext token exists only in
// the response that created or enrolled the node.
type NodeRecord struct {
	ID              string      `json:"id"`
	Name            string      `json:"name"`
	Country         string      `json:"country"`
	PublicIPv4      string      `json:"public_ipv4"`
	MaxRelays       int         `json:"max_relays"`
	Weight          float64     `json:"weight"`
	Status          string      `json:"status"`
	AgentTokenHash  string      `json:"agent_token_hash,omitempty"`
	EnrollTokenHash string      `json:"enroll_token_hash,omitempty"`
	EnrollExpiresAt time.Time   `json:"enroll_expires_at,omitempty"`
	CreatedAt       time.Time   `json:"created_at"`
	UpdatedAt       time.Time   `json:"updated_at"`
	AgentVersion    string      `json:"agent_version,omitempty"`
	ConfigVersion   uint64      `json:"config_version"`
	Health          node.Health `json:"health"`
}

// RouteRecord is one operator route. Exactly one of Route.Pattern and Rule is
// set: a domain route, or a default for a matcher rule name.
type RouteRecord struct {
	Route     routing.Route `json:"route"`
	Rule      string        `json:"rule,omitempty"`
	UpdatedAt time.Time     `json:"updated_at"`
}

// ClientRouteRecord overrides the route for one subscriber.
type ClientRouteRecord struct {
	ClientID  string    `json:"client_id"`
	Mode      string    `json:"mode"` // auto | manual
	Country   string    `json:"country,omitempty"`
	NodeID    string    `json:"node_id,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func putJSON(tx *bolt.Tx, bucket, key []byte, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return tx.Bucket(bucket).Put(key, data)
}

func getJSON(tx *bolt.Tx, bucket, key []byte, v any) (bool, error) {
	data := tx.Bucket(bucket).Get(key)
	if data == nil {
		return false, nil
	}
	return true, json.Unmarshal(data, v)
}

// ListNodes returns every node, sorted by id for deterministic API output.
func (db *DB) ListNodes() ([]NodeRecord, error) {
	out := make([]NodeRecord, 0)
	err := db.bolt.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketNodes).ForEach(func(k, v []byte) error {
			if v == nil {
				return nil
			}
			var n NodeRecord
			if err := json.Unmarshal(v, &n); err != nil {
				return err
			}
			out = append(out, n)
			return nil
		})
	})
	return out, err
}

func (db *DB) GetNode(id string) (*NodeRecord, error) {
	var n NodeRecord
	found := false
	err := db.bolt.View(func(tx *bolt.Tx) error {
		var err error
		found, err = getJSON(tx, bucketNodes, []byte(id), &n)
		return err
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNodeNotFound
	}
	return &n, nil
}

func (db *DB) PutNode(n NodeRecord) error {
	if strings.TrimSpace(n.ID) == "" {
		return errors.New("node id is required")
	}
	n.UpdatedAt = time.Now()
	if n.CreatedAt.IsZero() {
		n.CreatedAt = n.UpdatedAt
	}
	return db.bolt.Update(func(tx *bolt.Tx) error {
		return putJSON(tx, bucketNodes, []byte(n.ID), n)
	})
}

func (db *DB) DeleteNode(id string) error {
	return db.bolt.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketNodes).Delete([]byte(id))
	})
}

func (db *DB) FindNodeByAgentTokenHash(hash string) (*NodeRecord, error) {
	if hash == "" {
		return nil, ErrNodeNotFound
	}
	nodes, err := db.ListNodes()
	if err != nil {
		return nil, err
	}
	for i := range nodes {
		if nodes[i].AgentTokenHash == hash {
			return &nodes[i], nil
		}
	}
	return nil, ErrNodeNotFound
}

func (db *DB) FindNodeByEnrollTokenHash(hash string) (*NodeRecord, error) {
	if hash == "" {
		return nil, ErrNodeNotFound
	}
	nodes, err := db.ListNodes()
	if err != nil {
		return nil, err
	}
	for i := range nodes {
		if nodes[i].EnrollTokenHash == hash {
			return &nodes[i], nil
		}
	}
	return nil, ErrNodeNotFound
}

func (db *DB) ListRoutes() ([]RouteRecord, error) {
	out := make([]RouteRecord, 0)
	err := db.bolt.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketRoutes).ForEach(func(k, v []byte) error {
			if v == nil {
				return nil
			}
			var r RouteRecord
			if err := json.Unmarshal(v, &r); err != nil {
				return err
			}
			out = append(out, r)
			return nil
		})
	})
	return out, err
}

func (db *DB) PutRoute(r RouteRecord) error {
	if strings.TrimSpace(r.Route.ID) == "" {
		return errors.New("route id is required")
	}
	if err := r.Route.Normalize(); err != nil {
		return err
	}
	r.UpdatedAt = time.Now()
	return db.bolt.Update(func(tx *bolt.Tx) error {
		return putJSON(tx, bucketRoutes, []byte(r.Route.ID), r)
	})
}

func (db *DB) DeleteRoute(id string) error {
	return db.bolt.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketRoutes).Delete([]byte(id))
	})
}

func (db *DB) ListClientRoutes() ([]ClientRouteRecord, error) {
	out := make([]ClientRouteRecord, 0)
	err := db.bolt.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketClientRoutes).ForEach(func(k, v []byte) error {
			if v == nil {
				return nil
			}
			var r ClientRouteRecord
			if err := json.Unmarshal(v, &r); err != nil {
				return err
			}
			out = append(out, r)
			return nil
		})
	})
	return out, err
}

func (db *DB) GetClientRoute(clientID string) (*ClientRouteRecord, error) {
	var r ClientRouteRecord
	found := false
	err := db.bolt.View(func(tx *bolt.Tx) error {
		var err error
		found, err = getJSON(tx, bucketClientRoutes, []byte(clientID), &r)
		return err
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrClientRouteNotFound
	}
	return &r, nil
}

func (db *DB) PutClientRoute(r ClientRouteRecord) error {
	if strings.TrimSpace(r.ClientID) == "" {
		return errors.New("client id is required")
	}
	r.UpdatedAt = time.Now()
	return db.bolt.Update(func(tx *bolt.Tx) error {
		return putJSON(tx, bucketClientRoutes, []byte(r.ClientID), r)
	})
}

func (db *DB) DeleteClientRoute(clientID string) error {
	return db.bolt.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketClientRoutes).Delete([]byte(clientID))
	})
}
