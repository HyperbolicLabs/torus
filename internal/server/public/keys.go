package public

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"strings"
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func hmacSHA256(key []byte, msg string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}

func b32lower(b []byte) string { return strings.ToLower(b32.EncodeToString(b)) }

// keys derives every server-side identifier from the root pepper.
//
// Client digests are unkeyed hashes of identifiers with small search spaces
// (MACs, serials), so they are never stored or published. Two layers:
//
//	k         = HMAC(root, client digest)       stored privately
//	public id = prefix_ + b32(HMAC(display, k))  display = HMAC(root, "display/v1")
//
// so public IDs can be rotated by changing the display key and recomputing
// from k, without the client digests.
type keys struct {
	root, display, ip []byte
}

func newKeys(root []byte) keys {
	return keys{
		root:    root,
		display: hmacSHA256(root, "display/v1"),
		ip:      hmacSHA256(root, "ip/v1"),
	}
}

// private returns k for a client digest.
func (k keys) private(digest string) []byte { return hmacSHA256(k.root, digest) }

// public returns the published ID for a client digest ("" for "").
func (k keys) public(prefix, digest string) string {
	if digest == "" {
		return ""
	}
	return prefix + "_" + b32lower(hmacSHA256(k.display, string(k.private(digest))))[:26]
}

// ipPrefixHash is the private, keyed hash of a client's /24 or /48.
func (k keys) ipPrefixHash(p netip.Prefix) string {
	return b32lower(hmacSHA256(k.ip, p.String()))[:26]
}

// rekeyDoc rewrites every digest in a decoded JSON document in place,
// known fields or not: any key ending in "digest" (case-insensitive) that
// holds a string is replaced by its public ID; non-string values under such
// keys are dropped. It returns public ID -> hex(k) for each digest.
func (k keys) rekeyDoc(doc any) map[string]string {
	priv := map[string]string{}
	k.walk(doc, "", priv)
	return priv
}

func (k keys) walk(v any, parent string, priv map[string]string) {
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			k.walk(e, parent, priv)
		}
	case map[string]any:
		for key, val := range v {
			if !strings.HasSuffix(strings.ToLower(key), "digest") {
				k.walk(val, key, priv)
				continue
			}
			s, ok := val.(string)
			switch {
			case !ok:
				v[key] = nil
			case s != "":
				id := k.public(digestPrefix(parent, key, v), s)
				priv[id] = hex.EncodeToString(k.private(s))
				v[key] = id
			}
		}
	}
}

// digestPrefix says what a digest identifies: h (host), f (fabric), the
// component kind, gpu, nic, or d when unknown.
func digestPrefix(parent, key string, obj map[string]any) string {
	switch strings.ToLower(key) {
	case "hostdigest":
		return "h"
	case "fabricdigest":
		return "f"
	case "digest":
		switch parent {
		case "hosts", "host":
			return "h"
		case "fabric":
			return "f"
		case "gpus":
			return "gpu"
		case "nics":
			return "nic"
		case "components":
			if kind, _ := obj["kind"].(string); slugRE.MatchString(kind) && len(kind) <= 16 {
				return strings.ToLower(kind)
			}
			return "c"
		}
	}
	return "d"
}

// sanitize turns a received document into the stored one: NCCL variables
// redacted and every digest re-keyed. It returns the document and the
// private digest map.
func (k keys) sanitize(raw []byte) ([]byte, map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep integers such as sizeBytes exact
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, err
	}
	if m, ok := doc.(map[string]any); ok {
		if env, ok := m["environment"].(map[string]any); ok {
			if vars, ok := env["ncclVariables"].(map[string]any); ok {
				for name, val := range vars {
					if _, isString := val.(string); !isString || !ncclVariableAllowed(name) {
						vars[name] = redacted
					}
				}
			}
		}
	}
	priv := k.rekeyDoc(doc)
	out, err := json.Marshal(doc)
	return out, priv, err
}
