/* zlib 1.4 -- crc32.c
Copyright (C) 1995-2026 Mark Adler

This software is provided 'as-is', without any express or implied
warranty.  In no event will the authors be held liable for any damages
arising from the use of this software.

Permission is granted to anyone to use this software for any purpose,
including commercial applications, and to alter it and redistribute it
freely, subject to the following restrictions:

1. The origin of this software must not be misrepresented; you must not
   claim that you wrote the original software. If you use this software
   in a product, an acknowledgment in the product documentation would be
   appreciated but is not required.
2. Altered source versions must be plainly marked as such, and must not be
   misrepresented as being the original software.
3. This notice may not be removed or altered from any source distribution.

Jean-loup Gailly        Mark Adler
jloup@gzip.org          madler@alumni.caltech.edu

This file is an altered version of zlib: a translation of the C source into Go.
*/

package zlib

import "hash/crc32"

var ieeeTable = crc32.MakeTable(crc32.IEEE)

// CRC32 is crc32(). It uses the same reflected IEEE polynomial as zlib. As in
// zlib, a nil buffer requests the initial CRC and returns zero.
func CRC32(crc uint32, buf []byte) uint32 {
	if buf == nil {
		return 0
	}
	return crc32.Update(crc, ieeeTable, buf)
}
