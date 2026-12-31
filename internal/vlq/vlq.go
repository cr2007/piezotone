// Package vlq writes the variable-length quantity of Standard MIDI Files 1.0
// (MIDI Manufacturers Association, 1996), for the MIDI reader and the writer.
package vlq

// Append appends v to b, 7 bits a byte, with bit 7 set in each byte but the
// last.
func Append(b []byte, v uint32) []byte {
	for shift := 28; shift > 0; shift -= 7 {
		if high := v >> shift; high > 0 {
			b = append(b, byte(high)|0x80)
		}
	}
	return append(b, byte(v&0x7f))
}
