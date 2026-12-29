package core

import "C"

import (
	"unsafe"

	"github.com/cairophp/cairo/internal/wire"
)

// recordKeys is the names of the structs that cross to PHP as records, a
// record's number being its place (record.c). Taken as PHP starts and only
// read afterwards.
var recordKeys [][]string

//export goRecords
func goRecords() C.int {
	recordKeys = wire.TakeRecords()
	return C.int(len(recordKeys))
}

//export goRecordFields
func goRecordFields(record C.int) C.int {
	return C.int(len(recordKeys[record]))
}

// goRecordKey writes the name of a record's field into buf, which has room
// for wire.MaxRecordKey bytes, and returns its length, or -1 when the record
// has no such field.
//
//export goRecordKey
func goRecordKey(record, field C.int, buf *C.char, size C.int) C.int {
	keys := recordKeys[record]
	if int(field) >= len(keys) {
		return -1
	}
	return C.int(copy(unsafe.Slice((*byte)(unsafe.Pointer(buf)), int(size)), keys[field]))
}
