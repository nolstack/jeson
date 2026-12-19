package jeson

// validUTF8 reports whether s is well-formed UTF-8, as utf8.ValidString does.
//
// It runs an automaton whose states are bit offsets: the row for a byte holds,
// at each state's offset, the state that byte leads to, so a step is a table
// load and a shift with no branch. Words of plain ASCII between characters
// are skipped whole.
func validUTF8(s string) bool {
	var st uint64
	i := 0
	for ; i+8 <= len(s); i += 8 {
		if st == 0 && load64(s, i)&msb == 0 {
			continue
		}
		st = utf8Rows[s[i]] >> st & 63
		st = utf8Rows[s[i+1]] >> st & 63
		st = utf8Rows[s[i+2]] >> st & 63
		st = utf8Rows[s[i+3]] >> st & 63
		st = utf8Rows[s[i+4]] >> st & 63
		st = utf8Rows[s[i+5]] >> st & 63
		st = utf8Rows[s[i+6]] >> st & 63
		st = utf8Rows[s[i+7]] >> st & 63
		if st == utf8Bad {
			return false
		}
	}
	for ; i < len(s); i++ {
		st = utf8Rows[s[i]] >> st & 63
	}
	return st == 0
}

// The automaton's states, as bit offsets into a row: a complete character,
// one, two or three continuation bytes to go, the four states where the next
// byte's range is narrower, and the error state, which no byte leaves.
const (
	utf8Done = 6 * iota
	utf8Need1
	utf8Need2
	utf8Need3
	utf8AfterE0 // A0-BF, then one more
	utf8AfterED // 80-9F, then one more
	utf8AfterF0 // 90-BF, then two more
	utf8AfterF4 // 80-8F, then two more
	utf8Bad
)

var utf8Rows = func() (t [256]uint64) {
	for c := range t {
		// Every state goes to the error state unless set otherwise.
		for from := uint64(utf8Done); from <= utf8Bad; from += 6 {
			t[c] |= utf8Bad << from
		}
		set := func(from, to uint64) {
			t[c] = t[c]&^(63<<from) | to<<from
		}
		switch {
		case c < 0x80:
			set(utf8Done, utf8Done)
		case c >= 0xC2 && c <= 0xDF:
			set(utf8Done, utf8Need1)
		case c == 0xE0:
			set(utf8Done, utf8AfterE0)
		case c == 0xED:
			set(utf8Done, utf8AfterED)
		case c >= 0xE1 && c <= 0xEF:
			set(utf8Done, utf8Need2)
		case c == 0xF0:
			set(utf8Done, utf8AfterF0)
		case c >= 0xF1 && c <= 0xF3:
			set(utf8Done, utf8Need3)
		case c == 0xF4:
			set(utf8Done, utf8AfterF4)
		}
		if c >= 0x80 && c <= 0xBF {
			set(utf8Need1, utf8Done)
			set(utf8Need2, utf8Need1)
			set(utf8Need3, utf8Need2)
			if c >= 0xA0 {
				set(utf8AfterE0, utf8Need1)
			} else {
				set(utf8AfterED, utf8Need1)
			}
			if c >= 0x90 {
				set(utf8AfterF0, utf8Need2)
			} else {
				set(utf8AfterF4, utf8Need2)
			}
		}
	}
	return t
}()
