package i18n

import (
	"encoding/binary"
	"errors"
)

// ReadMO reads a compiled gettext catalog (a .mo file): the translation of
// each message. Contexts and plural forms are not used here and not read.
func ReadMO(data []byte) (map[string]string, error) {
	bad := errors.New("not a .mo file")
	if len(data) < 20 {
		return nil, bad
	}
	var order binary.ByteOrder
	switch binary.LittleEndian.Uint32(data) {
	case 0x950412de:
		order = binary.LittleEndian
	case 0xde120495:
		order = binary.BigEndian
	default:
		return nil, bad
	}
	count := int(order.Uint32(data[8:]))
	originals, translations := int(order.Uint32(data[12:])), int(order.Uint32(data[16:]))
	// text is the string that entry i of a table points at.
	text := func(table, i int) (string, bool) {
		at := table + 8*i
		if at < 0 || at+8 > len(data) {
			return "", false
		}
		length, offset := int(order.Uint32(data[at:])), int(order.Uint32(data[at+4:]))
		if length < 0 || offset < 0 || offset+length > len(data) {
			return "", false
		}
		return string(data[offset : offset+length]), true
	}
	if count < 0 || count > len(data)/16 {
		return nil, bad
	}
	messages := make(map[string]string, count)
	for i := range count {
		original, ok := text(originals, i)
		translation, ok2 := text(translations, i)
		if !ok || !ok2 {
			return nil, bad
		}
		// The entry of the empty string is the catalog's header.
		if original != "" {
			messages[original] = translation
		}
	}
	return messages, nil
}
