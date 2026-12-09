package hub

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/multiplexer-si/openplexer/internal/room"
)

var (
	errClaimKey         = errors.New("invalid idempotency key")
	errClaimKeyConflict = errors.New("idempotency key already used for a different claim")
)

type claimReceipt struct {
	Digest   [sha256.Size]byte `json:"digest"`
	Response json.RawMessage   `json:"response"`
	Expires  time.Time         `json:"expires_at"`
}

func claimKey(req request) (string, error) {
	values := req.Header.Values("Idempotency-Key")
	if len(values) == 0 {
		return "", nil
	}
	if len(values) != 1 || values[0] == "" || len(values[0]) > 128 ||
		!utf8.ValidString(values[0]) || strings.Contains(values[0], ",") {
		return "", errClaimKey
	}
	tuple, err := json.Marshal([3]string{req.roomID(), req.member, values[0]})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(tuple)), nil
}

func claimDigest(input room.ClaimPost) ([sha256.Size]byte, error) {
	text, err := json.Marshal(input)
	return sha256.Sum256(text), err
}

func (st *state) pruneClaimReceipts(now time.Time) bool {
	changed := false
	for key, receipt := range st.ClaimReceipts {
		if !receipt.Expires.After(now) {
			delete(st.ClaimReceipts, key)
			changed = true
		}
	}
	return changed
}

func (st *state) saveClaimReceipt(key string, digest [sha256.Size]byte, result any, now time.Time) (json.RawMessage, error) {
	text, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if st.ClaimReceipts == nil {
		st.ClaimReceipts = make(map[string]claimReceipt)
	}
	st.ClaimReceipts[key] = claimReceipt{Digest: digest, Response: text, Expires: now.Add(24 * time.Hour)}
	return text, nil
}
