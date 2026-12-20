// Package ledgerkey builds the base64-encoded LedgerKey XDR that
// `focus capture ledger-entry` and capture.Source expect.
//
// For a full guide on using these helpers in state-archival tests — including
// TTL extension assertions and rent-fee verification — see
// docs/guides/state_archival_testing.md.
//
// Constructing a LedgerKey directly with the generated SDK types means filling
// in nested union arms and pointers for each entry kind. These helpers take
// the values a test already has — an address, an asset, a contract id — and
// return the canonical key string.
//
// ConfigSetting covers the network's upgradeable values, the ConfigSettingEntry
// records a protocol upgrade writes: a cost model, the state archival
// parameters, the eviction cursor. The key names the setting by its
// ConfigSettingID alone, because the id is what identifies the entry:
//
//	key := ledgerkey.ConfigSetting(xdr.ConfigSettingIdConfigSettingStateArchival)
//
// The state-eviction cursor is one of those settings rather than an entry of
// its own, so EvictionIterator is the shortcut for its key:
//
//	cursor := ledgerkey.EvictionIterator()
//
// Both return base64 XDR, ready for capture.Source or AssertLedgerKeyEqual.
package ledgerkey

import (
	"container/list"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

// defaultCacheCapacity bounds the number of decoded keys kept in memory.
// The cache is an LRU so long fuzzing or benchmark runs that touch millions of
// distinct keys keep their memory flat.
const defaultCacheCapacity = 1024

// keyCacheEntry is a cached LedgerKey stored as its canonical binary XDR.
// Storing bytes instead of xdr.LedgerKey keeps the cache immutable: every
// Decode call unmarshals a fresh value, so a caller mutating the returned key
// cannot corrupt the cache or another caller's key.
type keyCacheEntry struct {
	key  string
	raw  []byte
	elem *list.Element
}

// keyCache is a small dependency-free LRU guarded by a mutex. All operations
// are serialized, so CacheLen is exact even with concurrent decoders.
type keyCache struct {
	mu       sync.Mutex
	capacity int
	order    *list.List
	entries  map[string]*keyCacheEntry
}

func newKeyCache(capacity int) *keyCache {
	return &keyCache{
		capacity: capacity,
		order:    list.New(),
		entries:  make(map[string]*keyCacheEntry),
	}
}

var decodedKeyCache = newKeyCache(defaultCacheCapacity)

// get returns a copy of the cached binary XDR for key, marking it recent.
func (c *keyCache) get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(entry.elem)
	return append([]byte(nil), entry.raw...), true
}

// put stores raw under key, evicting the least recently used entry when full.
func (c *keyCache) put(key string, raw []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.capacity <= 0 {
		return
	}
	if entry, ok := c.entries[key]; ok {
		entry.raw = append([]byte(nil), raw...)
		c.order.MoveToFront(entry.elem)
		return
	}
	entry := &keyCacheEntry{key: key, raw: append([]byte(nil), raw...)}
	entry.elem = c.order.PushFront(entry)
	c.entries[key] = entry
	for len(c.entries) > c.capacity {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		evicted, ok := oldest.Value.(*keyCacheEntry)
		c.order.Remove(oldest)
		if !ok {
			continue
		}
		delete(c.entries, evicted.key)
	}
}

func (c *keyCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order.Init()
	c.entries = make(map[string]*keyCacheEntry)
}

func (c *keyCache) length() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// setCapacityForTest changes the capacity and clears the cache.
func (c *keyCache) setCapacityForTest(capacity int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.capacity = capacity
	c.order.Init()
	c.entries = make(map[string]*keyCacheEntry)
}

// Decode decodes a base64-encoded LedgerKey string into an xdr.LedgerKey.
//
// Decoded keys are memoized in a bounded LRU. The cache stores canonical
// binary XDR and every call returns a fresh deep copy (unmarshaled anew), so
// mutating the returned key never affects later calls.
func Decode(b64 string) (xdr.LedgerKey, error) {
	b64 = strings.TrimSpace(b64)
	if raw, ok := decodedKeyCache.get(b64); ok {
		var cached xdr.LedgerKey
		if err := cached.UnmarshalBinary(raw); err == nil {
			return cached, nil
		}
	}

	var key xdr.LedgerKey
	if err := xdr.SafeUnmarshalBase64(b64, &key); err != nil {
		return xdr.LedgerKey{}, fmt.Errorf("decode ledger key: %w", err)
	}

	if raw, err := key.MarshalBinary(); err == nil {
		decodedKeyCache.put(b64, raw)
	}
	return key, nil
}

// ClearCache clears all entries from the ledger key cache.
func ClearCache() {
	decodedKeyCache.clear()
}

// CacheLen returns the number of entries currently stored in the ledger key cache.
func CacheLen() int {
	return decodedKeyCache.length()
}

// Account returns the LedgerKey for an account, as base64 XDR.
func Account(address string) (string, error) {
	accountID, err := xdr.AddressToAccountId(address)
	if err != nil {
		return "", fmt.Errorf("parse account address %q: %w", address, err)
	}

	var key xdr.LedgerKey
	if err := key.SetAccount(accountID); err != nil {
		return "", fmt.Errorf("build account ledger key: %w", err)
	}
	return encode(key)
}

// Trustline returns the LedgerKey for a trustline owned by address, as base64
// XDR. The asset must be native or a credit asset; a pool-share asset is not a
// trustline key.
func Trustline(address string, asset xdr.Asset) (string, error) {
	accountID, err := xdr.AddressToAccountId(address)
	if err != nil {
		return "", fmt.Errorf("parse account address %q: %w", address, err)
	}
	if err := validateAsset(asset); err != nil {
		return "", err
	}

	var key xdr.LedgerKey
	if err := key.SetTrustline(accountID, asset.ToTrustLineAsset()); err != nil {
		return "", fmt.Errorf("build trustline ledger key: %w", err)
	}
	return encode(key)
}

// ContractData returns the LedgerKey for a contract's data entry, as base64
// XDR.
//
// contractID is the strkey "C…" address. key is the contract data key and
// accepts an xdr.ScVal, base64 XDR, raw XDR bytes, or a plain string, which is
// treated as a symbol because that is the common contract key.
func ContractData(
	contractID string,
	key focus.Value,
	durability xdr.ContractDataDurability,
) (string, error) {
	contract, err := contractAddress(contractID)
	if err != nil {
		return "", err
	}
	switch durability {
	case xdr.ContractDataDurabilityPersistent, xdr.ContractDataDurabilityTemporary:
	default:
		return "", fmt.Errorf("contract data durability %d is neither persistent nor temporary", durability)
	}

	keyVal, err := scVal(key)
	if err != nil {
		return "", fmt.Errorf("parse contract data key: %w", err)
	}

	var ledgerKey xdr.LedgerKey
	if err := ledgerKey.SetContractData(contract, keyVal, durability); err != nil {
		return "", fmt.Errorf("build contract data ledger key: %w", err)
	}
	return encode(ledgerKey)
}

// ContractCode returns the LedgerKey for contract code with the given hash, as
// base64 XDR.
func ContractCode(hash [32]byte) (string, error) {
	var key xdr.LedgerKey
	if err := key.SetContractCode(xdr.Hash(hash)); err != nil {
		return "", fmt.Errorf("build contract code ledger key: %w", err)
	}
	return encode(key)
}

// TTL returns the LedgerEntryTypeTtl LedgerKey corresponding to an inner
// contract data or contract code LedgerKey, as base64 XDR.
//
// In Soroban state archival, a TTL entry is keyed by the SHA-256 hash of the
// XDR-encoded inner LedgerKey. Passing an already-hashed TTL key returns it
// unchanged in canonical base64 XDR.
func TTL(inner focus.Value) (string, error) {
	hash, err := TTLKeyHash(inner)
	if err != nil {
		return "", err
	}
	var key xdr.LedgerKey
	if err := key.SetTtl(hash); err != nil {
		return "", fmt.Errorf("build ttl ledger key: %w", err)
	}
	return encode(key)
}

// TTLKeyHash computes the SHA-256 hash identifying the TTL entry for a
// contract data or contract code LedgerKey.
func TTLKeyHash(inner focus.Value) (xdr.Hash, error) {
	var key xdr.LedgerKey
	switch v := inner.(type) {
	case xdr.LedgerKey:
		key = v
	case *xdr.LedgerKey:
		if v == nil {
			return xdr.Hash{}, fmt.Errorf("ledger key is a nil *xdr.LedgerKey")
		}
		key = *v
	case string:
		decoded, err := Decode(v)
		if err != nil {
			return xdr.Hash{}, err
		}
		key = decoded
	default:
		encoded, _, err := focus.Encode(inner, "LedgerKey")
		if err != nil {
			return xdr.Hash{}, fmt.Errorf("parse inner ledger key: %w", err)
		}
		decoded, err := Decode(encoded)
		if err != nil {
			return xdr.Hash{}, err
		}
		key = decoded
	}

	if key.Type == xdr.LedgerEntryTypeTtl && key.Ttl != nil {
		return key.Ttl.KeyHash, nil
	}
	raw, err := key.MarshalBinary()
	if err != nil {
		return xdr.Hash{}, fmt.Errorf("encode inner ledger key for ttl hash: %w", err)
	}
	return xdr.Hash(sha256.Sum256(raw)), nil
}

// ConfigSetting returns the LedgerKey for the network configuration setting
// identified by settingID, as base64 XDR.
//
// A configuration setting is the entry a protocol upgrade writes to change a
// network-wide value, so a test that exercises an upgrade — or reads back what
// the upgrade left — names the setting by its id and no other field.
//
// Every id in the ConfigSettingID enum builds a key. An id the enum does not
// define is not a setting the protocol can hold, so there is no entry to
// address and the builder returns the empty string; a caller that has an id of
// unknown provenance can check for it with ValidEnum first.
func ConfigSetting(settingID xdr.ConfigSettingId) string {
	key := xdr.LedgerKey{
		Type:          xdr.LedgerEntryTypeConfigSetting,
		ConfigSetting: &xdr.LedgerKeyConfigSetting{ConfigSettingId: settingID},
	}
	encoded, err := encode(key)
	if err != nil {
		// The only key that does not encode is one whose id falls outside the
		// enum, which this builder's signature has no error to report.
		return ""
	}
	return encoded
}

// EvictionIterator returns the LedgerKey for the state-eviction cursor, as
// base64 XDR.
//
// The cursor is not an entry of its own: the protocol keeps an
// xdr.EvictionIterator — the bucket list level, bucket and offset where the
// eviction scan stopped — in the CONFIG_SETTING_EVICTION_ITERATOR setting. Its
// key is that setting's ConfigSetting key, which is what this returns.
func EvictionIterator() string {
	return ConfigSetting(xdr.ConfigSettingIdConfigSettingEvictionIterator)
}

// contractAddress decodes a strkey contract id into the ScAddress a contract
// data key names.
func contractAddress(contractID string) (xdr.ScAddress, error) {
	raw, err := strkey.Decode(strkey.VersionByteContract, contractID)
	if err != nil {
		return xdr.ScAddress{}, fmt.Errorf("parse contract address %q: %w", contractID, err)
	}

	var id xdr.ContractId
	copy(id[:], raw)
	return xdr.ScAddress{
		Type:       xdr.ScAddressTypeScAddressTypeContract,
		ContractId: &id,
	}, nil
}

// scVal converts an accepted contract data key into an ScVal.
func scVal(v focus.Value) (xdr.ScVal, error) {
	switch val := v.(type) {
	case xdr.ScVal:
		return val, nil
	case *xdr.ScVal:
		if val == nil {
			return xdr.ScVal{}, fmt.Errorf("key is a nil *xdr.ScVal")
		}
		return *val, nil
	case string:
		// Try base64 XDR first, then fall back to a symbol, matching how the
		// event matchers read a plain string.
		if sv, err := decodeScVal(val); err == nil {
			return sv, nil
		}
		sym := xdr.ScSymbol(val)
		return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}, nil
	default:
		encoded, _, err := focus.Encode(v, "ScVal")
		if err != nil {
			return xdr.ScVal{}, err
		}
		return decodeScVal(encoded)
	}
}

// decodeScVal decodes a base64-encoded ScVal.
func decodeScVal(payload string) (xdr.ScVal, error) {
	var out xdr.ScVal
	if err := xdr.SafeUnmarshalBase64(payload, &out); err != nil {
		return xdr.ScVal{}, err
	}
	return out, nil
}

// validateAsset rejects an asset whose union arm does not match its type, so
// building the key reports an error instead of panicking inside the SDK's
// conversion helper.
func validateAsset(asset xdr.Asset) error {
	switch asset.Type {
	case xdr.AssetTypeAssetTypeNative:
		return nil
	case xdr.AssetTypeAssetTypeCreditAlphanum4:
		if asset.AlphaNum4 == nil {
			return fmt.Errorf("asset is alphanum4 but carries no alphanum4 arm")
		}
		return nil
	case xdr.AssetTypeAssetTypeCreditAlphanum12:
		if asset.AlphaNum12 == nil {
			return fmt.Errorf("asset is alphanum12 but carries no alphanum12 arm")
		}
		return nil
	default:
		return fmt.Errorf("asset type %d is not a trustline asset", asset.Type)
	}
}

// Encode returns the canonical base64 XDR of a ledger key.
func Encode(key xdr.LedgerKey) (string, error) {
	return encode(key)
}

// encode returns the canonical base64 XDR of a ledger key.
func encode(key xdr.LedgerKey) (string, error) {
	encoded, err := key.MarshalBinaryBase64()
	if err != nil {
		return "", fmt.Errorf("encode ledger key: %w", err)
	}
	return encoded, nil
}
