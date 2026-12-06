package nodefs

// The names of the libc functions <dirent.h> and <stdlib.h> declare on
// amd64: the variants with 64-bit inode numbers and the realpath(3) that
// takes a NULL buffer.
const (
	symOpendir  = "opendir$INODE64"
	symReaddirR = "readdir_r$INODE64"
	symRealpath = "realpath$DARWIN_EXTSN"
)
