package hosts

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
)

// authenticator is a software passkey: one ES256 credential, made with create and used with get.
// origin is what its browser claims the page's origin is. A synced one, like most phone passkeys,
// keeps its sign count at 0.
type authenticator struct {
	t          *testing.T
	origin     string
	synced     bool
	key        *ecdsa.PrivateKey
	credID     []byte
	userHandle []byte
	count      uint32
}

func newAuthenticator(t *testing.T, origin string) *authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &authenticator{t: t, origin: origin, key: key, credID: id}
}

var b64 = base64.RawURLEncoding

const (
	flagUP = 0x01
	flagUV = 0x04
	flagAT = 0x40
)

func (a *authenticator) authData(rpID string, flags byte) []byte {
	rp := sha256.Sum256([]byte(rpID))
	data := append(rp[:], flags)
	return binary.BigEndian.AppendUint32(data, a.count)
}

func (a *authenticator) clientData(typ string, challenge protocol.URLEncodedBase64) []byte {
	data, err := json.Marshal(map[string]any{
		"type":        typ,
		"challenge":   b64.EncodeToString(challenge),
		"origin":      a.origin,
		"crossOrigin": false,
	})
	if err != nil {
		a.t.Fatal(err)
	}
	return data
}

// create answers navigator.credentials.create with options, as JSON for the finish endpoint.
func (a *authenticator) create(options protocol.CredentialCreation) []byte {
	a.t.Helper()
	o := options.Response
	handle, ok := o.User.ID.(string)
	if !ok {
		a.t.Fatalf("user.id %T", o.User.ID)
	}
	var err error
	if a.userHandle, err = b64.DecodeString(handle); err != nil {
		a.t.Fatal(err)
	}
	pub, err := a.key.PublicKey.Bytes() // 0x04 || x || y
	if err != nil {
		a.t.Fatal(err)
	}
	coseKey, err := webauthncbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: pub[1:33], -3: pub[33:]})
	if err != nil {
		a.t.Fatal(err)
	}
	authData := a.authData(o.RelyingParty.ID, flagUP|flagUV|flagAT)
	authData = append(authData, make([]byte, 16)...) // AAGUID
	authData = binary.BigEndian.AppendUint16(authData, uint16(len(a.credID)))
	authData = append(authData, a.credID...)
	authData = append(authData, coseKey...)
	attestation, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": authData})
	if err != nil {
		a.t.Fatal(err)
	}
	return a.marshal(map[string]any{
		"clientDataJSON":    b64.EncodeToString(a.clientData("webauthn.create", o.Challenge)),
		"attestationObject": b64.EncodeToString(attestation),
		"transports":        []string{"internal"},
	})
}

// get answers navigator.credentials.get with options, as JSON for the finish endpoint.
func (a *authenticator) get(options protocol.CredentialAssertion) []byte {
	a.t.Helper()
	o := options.Response
	if !a.synced {
		a.count++
	}
	authData := a.authData(o.RelyingPartyID, flagUP|flagUV)
	clientData := a.clientData("webauthn.get", o.Challenge)
	clientHash := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(append([]byte{}, authData...), clientHash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		a.t.Fatal(err)
	}
	return a.marshal(map[string]any{
		"clientDataJSON":    b64.EncodeToString(clientData),
		"authenticatorData": b64.EncodeToString(authData),
		"signature":         b64.EncodeToString(sig),
		"userHandle":        b64.EncodeToString(a.userHandle),
	})
}

func (a *authenticator) marshal(response map[string]any) []byte {
	data, err := json.Marshal(map[string]any{
		"id":                      b64.EncodeToString(a.credID),
		"rawId":                   b64.EncodeToString(a.credID),
		"type":                    "public-key",
		"authenticatorAttachment": "platform",
		"clientExtensionResults":  map[string]any{},
		"response":                response,
	})
	if err != nil {
		a.t.Fatal(err)
	}
	return data
}
