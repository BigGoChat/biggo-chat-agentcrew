// Package po holds what agcrew says to people in the languages other
// than the one the messages are written in.
//
// The messages in the code are in English, and each is the msgid of an
// entry in <language>.po here: zh_TW.po, ja.po. The .mo next to a .po is that
// file compiled, and is what the executable carries. After adding or
// changing a message, or a translation, run
//
//	go generate ./po
//
// which brings the .po files in line with the code (a new message gets an
// empty entry to fill in, one that is gone is dropped) and compiles them.
// The tests fail while a message lacks a translation or a .mo is behind.
package po

import "embed"

//go:generate go run ../cmd/potool

// Files are the compiled catalogs, <language>.mo.
//
//go:embed *.mo
var Files embed.FS
