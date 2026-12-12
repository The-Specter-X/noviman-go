package noviman

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// One password format. Do not accept cost parameters from a stored string.
const (
	passwordMemory = 32 * 1024 // KiB per operation
	passwordPasses = 3
	passwordLanes  = 1
	saltBytes      = 16
	keyBytes       = 32
)

var hashPrefix = fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$", argon2.Version, passwordMemory, passwordPasses, passwordLanes)

// Bound memory use across registration, sign-in and privileged confirmations.
var passwordSlots = make(chan struct{}, 2)

func derivePassword(password string, salt []byte) []byte {
	select {
	case passwordSlots <- struct{}{}:
		defer func() { <-passwordSlots }()
	default:
		panic(failure{503, "سرور مشغول است. چند لحظهٔ دیگر تلاش کنید."})
	}
	return argon2.IDKey([]byte(password), salt, passwordPasses, passwordMemory, passwordLanes, keyBytes)
}

func passwordHash(password string) string {
	require(validNewPassword(password), 422, passwordHelp)
	salt := make([]byte, saltBytes)
	_, err := rand.Read(salt)
	check(err)
	enc := base64.RawStdEncoding
	return hashPrefix + enc.EncodeToString(salt) + "$" + enc.EncodeToString(derivePassword(password, salt))
}

func matches(stored, password string) bool {
	if !validNewPassword(password) {
		return false
	}
	payload, valid := strings.CutPrefix(stored, hashPrefix)
	a, b, ok := strings.Cut(payload, "$")
	enc := base64.RawStdEncoding.Strict()
	salt, se := enc.DecodeString(a)
	key, ke := enc.DecodeString(b)
	if !valid || !ok || se != nil || ke != nil || len(salt) != saltBytes || len(key) != keyBytes || len(a) != enc.EncodedLen(saltBytes) || len(b) != enc.EncodedLen(keyBytes) {
		// Unknown accounts still incur one derivation.
		derivePassword(password, make([]byte, saltBytes))
		return false
	}
	return subtle.ConstantTimeCompare(key, derivePassword(password, salt)) == 1
}
