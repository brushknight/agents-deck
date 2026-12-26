package mdns

// The DNS wire format, as much of it as DNS-SD needs: questions, and PTR,
// SRV, TXT, A and AAAA records (RFC 1035, RFC 6762, RFC 6763). Names are
// written without compression and read with it (other responders compress).
// Reading is bounded everywhere: a packet from the LAN is anyone's.

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"strings"
)

const (
	typeA    = 1
	typePTR  = 12
	typeTXT  = 16
	typeAAAA = 28
	typeSRV  = 33
	typeANY  = 255

	classIN    = 1
	cacheFlush = 0x8000 // in a record's class: this record replaces the ones cached for the name
	unicastQ   = 0x8000 // in a question's class: answer by unicast (QU)

	maxPacket    = 9000 // RFC 6762 §17
	maxQuestions = 32
	maxRecords   = 128
)

var errShort = errors.New("mdns: packet too short")

type question struct {
	name  string // lowercase, no trailing dot
	qtype uint16
}

type record struct {
	name  string // lowercase, no trailing dot
	rtype uint16
	flush bool
	ttl   uint32

	target string     // PTR, SRV
	port   uint16     // SRV
	txt    []string   // TXT
	ip     netip.Addr // A, AAAA
}

type message struct {
	id        uint16
	response  bool
	questions []question
	answers   []record
	extra     []record // additional records (and authority, when reading)
}

// ---- writing ----------------------------------------------------------------------------------

func (m message) pack() ([]byte, error) {
	b := make([]byte, 12, 512)
	binary.BigEndian.PutUint16(b[0:], m.id)
	if m.response {
		binary.BigEndian.PutUint16(b[2:], 0x8400) // QR, AA
	}
	binary.BigEndian.PutUint16(b[4:], uint16(len(m.questions)))
	binary.BigEndian.PutUint16(b[6:], uint16(len(m.answers)))
	binary.BigEndian.PutUint16(b[10:], uint16(len(m.extra)))
	var err error
	for _, q := range m.questions {
		if b, err = putName(b, q.name); err != nil {
			return nil, err
		}
		b = binary.BigEndian.AppendUint16(b, q.qtype)
		b = binary.BigEndian.AppendUint16(b, classIN)
	}
	for _, r := range append(append([]record{}, m.answers...), m.extra...) {
		if b, err = putRecord(b, r); err != nil {
			return nil, err
		}
	}
	if len(b) > maxPacket {
		return nil, errors.New("mdns: packet too long")
	}
	return b, nil
}

func putName(b []byte, name string) ([]byte, error) {
	if len(name) > 253 {
		return nil, errors.New("mdns: name too long")
	}
	for _, l := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if l == "" || len(l) > 63 {
			return nil, errors.New("mdns: bad label in " + name)
		}
		b = append(b, byte(len(l)))
		b = append(b, l...)
	}
	return append(b, 0), nil
}

func putRecord(b []byte, r record) ([]byte, error) {
	var err error
	if b, err = putName(b, r.name); err != nil {
		return nil, err
	}
	class := uint16(classIN)
	if r.flush {
		class |= cacheFlush
	}
	b = binary.BigEndian.AppendUint16(b, r.rtype)
	b = binary.BigEndian.AppendUint16(b, class)
	b = binary.BigEndian.AppendUint32(b, r.ttl)
	lenAt := len(b)
	b = append(b, 0, 0)
	switch r.rtype {
	case typePTR:
		b, err = putName(b, r.target)
	case typeSRV:
		b = append(b, 0, 0, 0, 0) // priority, weight
		b = binary.BigEndian.AppendUint16(b, r.port)
		b, err = putName(b, r.target)
	case typeTXT:
		if len(r.txt) == 0 {
			b = append(b, 0)
		}
		for _, s := range r.txt {
			if len(s) > 255 {
				return nil, errors.New("mdns: TXT string too long")
			}
			b = append(b, byte(len(s)))
			b = append(b, s...)
		}
	case typeA:
		a := r.ip.As4()
		b = append(b, a[:]...)
	case typeAAAA:
		a := r.ip.As16()
		b = append(b, a[:]...)
	default:
		return nil, errors.New("mdns: record type not written")
	}
	if err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint16(b[lenAt:], uint16(len(b)-lenAt-2))
	return b, nil
}

// ---- reading ----------------------------------------------------------------------------------

func unpack(b []byte) (message, error) {
	var m message
	if len(b) < 12 {
		return m, errShort
	}
	if len(b) > maxPacket {
		return m, errors.New("mdns: packet too long")
	}
	m.id = binary.BigEndian.Uint16(b[0:])
	flags := binary.BigEndian.Uint16(b[2:])
	m.response = flags&0x8000 != 0
	if flags&0x7800 != 0 { // opcode: only standard queries
		return m, errors.New("mdns: not a standard query")
	}
	qd := int(binary.BigEndian.Uint16(b[4:]))
	an := int(binary.BigEndian.Uint16(b[6:]))
	ns := int(binary.BigEndian.Uint16(b[8:]))
	ar := int(binary.BigEndian.Uint16(b[10:]))
	if qd > maxQuestions || an+ns+ar > maxRecords {
		return m, errors.New("mdns: too many entries")
	}
	off := 12
	for range qd {
		name, n, err := readName(b, off)
		if err != nil {
			return m, err
		}
		off = n
		if off+4 > len(b) {
			return m, errShort
		}
		m.questions = append(m.questions, question{name: name, qtype: binary.BigEndian.Uint16(b[off:])})
		off += 4
	}
	for i := range an + ns + ar {
		r, n, err := readRecord(b, off)
		if err != nil {
			return m, err
		}
		off = n
		if r.rtype == 0 {
			continue // a type not read here
		}
		if i < an {
			m.answers = append(m.answers, r)
		} else {
			m.extra = append(m.extra, r)
		}
	}
	return m, nil
}

// readName reads the name at off, following compression pointers (each
// must point back, at most 32 of them); it returns where the name ends
// at off.
func readName(b []byte, off int) (string, int, error) {
	var labels []string
	end := -1
	size := 0
	for hops := 0; ; {
		if off >= len(b) {
			return "", 0, errShort
		}
		l := int(b[off])
		switch {
		case l == 0:
			if end < 0 {
				end = off + 1
			}
			return strings.ToLower(strings.Join(labels, ".")), end, nil
		case l&0xC0 == 0xC0:
			if off+1 >= len(b) {
				return "", 0, errShort
			}
			ptr := int(binary.BigEndian.Uint16(b[off:]) & 0x3FFF)
			if ptr >= off || hops >= 32 {
				return "", 0, errors.New("mdns: bad name pointer")
			}
			hops++
			if end < 0 {
				end = off + 2
			}
			off = ptr
		case l&0xC0 != 0:
			return "", 0, errors.New("mdns: bad label")
		default:
			if off+1+l > len(b) {
				return "", 0, errShort
			}
			size += l + 1
			if size > 255 {
				return "", 0, errors.New("mdns: name too long")
			}
			labels = append(labels, string(b[off+1:off+1+l]))
			off += 1 + l
		}
	}
}

// readRecord reads the record at off. One of a type not read here comes
// back with rtype 0.
func readRecord(b []byte, off int) (record, int, error) {
	var r record
	name, off, err := readName(b, off)
	if err != nil {
		return r, 0, err
	}
	if off+10 > len(b) {
		return r, 0, errShort
	}
	rtype := binary.BigEndian.Uint16(b[off:])
	class := binary.BigEndian.Uint16(b[off+2:])
	ttl := binary.BigEndian.Uint32(b[off+4:])
	rdlen := int(binary.BigEndian.Uint16(b[off+8:]))
	off += 10
	if off+rdlen > len(b) {
		return r, 0, errShort
	}
	data, next := b[off:off+rdlen], off+rdlen
	if class&^cacheFlush != classIN {
		return record{}, next, nil
	}
	r = record{name: name, rtype: rtype, flush: class&cacheFlush != 0, ttl: ttl}
	switch rtype {
	case typePTR:
		if r.target, _, err = readName(b, off); err != nil {
			return r, 0, err
		}
	case typeSRV:
		if rdlen < 7 {
			return r, 0, errShort
		}
		r.port = binary.BigEndian.Uint16(data[4:])
		if r.target, _, err = readName(b, off+6); err != nil {
			return r, 0, err
		}
	case typeTXT:
		for i := 0; i < len(data); {
			l := int(data[i])
			if i+1+l > len(data) {
				return r, 0, errShort
			}
			if l > 0 {
				r.txt = append(r.txt, string(data[i+1:i+1+l]))
			}
			i += 1 + l
		}
	case typeA:
		if rdlen != 4 {
			return r, 0, errors.New("mdns: bad A record")
		}
		r.ip = netip.AddrFrom4([4]byte(data))
	case typeAAAA:
		if rdlen != 16 {
			return r, 0, errors.New("mdns: bad AAAA record")
		}
		r.ip = netip.AddrFrom16([16]byte(data))
	default:
		return record{}, next, nil
	}
	return r, next, nil
}
