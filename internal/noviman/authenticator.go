package noviman

import (
	"encoding/base32"
	"net/url"
	"strings"

	"rsc.io/qr"
)

func enrollmentURI(username, secret string) string {
	params := url.Values{"issuer": {"Noviman"}, "secret": {secret}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/Noviman:" + url.PathEscape(username) + "?" + params.Encode()
}

func enrollmentQR(c *call) any {
	require(!c.staffReader(), 403, "دسترسی مجاز نیست")
	row := c.one("SELECT enrollment FROM sessions WHERE digest=$1 AND user_id=$2 AND enrollment IS NOT NULL AND enrollment_until>now()", c.session["digest"], c.uid)
	secret := base32.StdEncoding.EncodeToString(c.s.openFactor(c.uid, str(row["enrollment"])))
	code, err := qr.Encode(enrollmentURI(str(c.user["username"]), secret), qr.M)
	check(err)
	code.Scale = 6
	c.w.Header().Set("Referrer-Policy", "no-referrer")
	c.w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	return fileBody{code.PNG(), "image/png"}
}

// TerminalQR is only displayed by the interactive operator recovery command.
// Render two rows at a time, with a four-module quiet zone on all sides.
func TerminalQR(username, secret string) string {
	code, err := qr.Encode(enrollmentURI(username, secret), qr.M)
	if err != nil {
		return ""
	}
	var out strings.Builder
	for y := -4; y < code.Size+4; y += 2 {
		out.WriteString("\x1b[30;107m")
		for x := -4; x < code.Size+4; x++ {
			top, bottom := code.Black(x, y), code.Black(x, y+1)
			switch {
			case top && bottom:
				out.WriteRune('█')
			case top:
				out.WriteRune('▀')
			case bottom:
				out.WriteRune('▄')
			default:
				out.WriteByte(' ')
			}
		}
		out.WriteString("\x1b[0m\n")
	}
	return out.String()
}
