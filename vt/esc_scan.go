package vt

type escScanState uint8

const (
	escGround escScanState = iota
	escAfterEsc
	escInEscInter
	escInCsi
	escAfterUnderscore
	escInApcG
	escInApcEsc
	escInOsc
	escInOscEsc
	escInOtherStr
	escInOtherStrEsc
)

func (p *PaneVT) advanceEscState(chunk []byte) {
	st := p.escState
	for _, b := range chunk {
		if b == 0x18 || b == 0x1a {
			st = escGround
			continue
		}
		st = stepEscState(st, b)
	}
	p.escState = st
}

func endEscState(st escScanState, data []byte) escScanState {
	for _, b := range data {
		if b == 0x18 || b == 0x1a {
			st = escGround
			continue
		}
		st = stepEscState(st, b)
	}
	return st
}

func stepStringBody(b byte, st, escSt escScanState, allowBel bool) escScanState {
	if b == 0x9c || (allowBel && b == 0x07) {
		return escGround
	}
	if b == 0x1b {
		return escSt
	}
	return st
}

func stepNonGroundEsc(st escScanState, b byte) escScanState {
	switch st {
	case escAfterEsc:
		return stepAfterEsc(b)
	case escInEscInter:
		if b >= 0x20 && b <= 0x2f {
			return escInEscInter
		}
		if b == 0x1b {
			return escAfterEsc
		}
		return escGround
	case escInCsi:
		if b >= 0x40 && b <= 0x7e {
			return escGround
		}
		if b == 0x1b {
			return escAfterEsc
		}
		return escInCsi
	default:
		return stepStringEscState(st, b)
	}
}

func stepStringEscState(st escScanState, b byte) escScanState {
	switch st {
	case escAfterUnderscore:
		if b == 'G' {
			return escInApcG
		}
		return stepStringBody(b, escInOtherStr, escInOtherStrEsc, false)
	case escInApcG:
		return stepStringBody(b, escInApcG, escInApcEsc, false)
	case escInApcEsc:
		return stepStrEsc(b, escInApcG, escInApcEsc)
	case escInOsc:
		return stepStringBody(b, escInOsc, escInOscEsc, true)
	case escInOscEsc:
		return stepStrEsc(b, escInOsc, escInOscEsc)
	case escInOtherStr:
		return stepStringBody(b, escInOtherStr, escInOtherStrEsc, false)
	case escInOtherStrEsc:
		return stepStrEsc(b, escInOtherStr, escInOtherStrEsc)
	}
	return st
}

func stepEscState(st escScanState, b byte) escScanState {
	if st == escGround {
		if b == 0x1b {
			return escAfterEsc
		}
		return escGround
	}
	return stepNonGroundEsc(st, b)
}

func stepAfterEsc(b byte) escScanState {
	if b >= 0x20 && b <= 0x2f {
		return escInEscInter
	}
	switch b {
	case '[':
		return escInCsi
	case '_':
		return escAfterUnderscore
	case ']':
		return escInOsc
	case 'P', 'X', '^':
		return escInOtherStr
	case 0x1b:
		return escAfterEsc
	default:
		return escGround
	}
}

func stepStrEsc(b byte, cont, esc escScanState) escScanState {
	if b == '\\' {
		return escGround
	}
	if b == 0x1b {
		return esc
	}
	return cont
}
