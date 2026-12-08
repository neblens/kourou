package model

import "unicode"

func Invisible(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Bidi_Control) || r == '\u200b' || r == '\ufeff'
}
