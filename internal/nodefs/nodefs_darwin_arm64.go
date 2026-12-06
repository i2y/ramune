package nodefs

// The names of the libc functions <dirent.h> and <stdlib.h> declare: on
// arm64 every struct dirent has 64-bit inode numbers and realpath(3) takes a
// NULL buffer, without suffixes.
const (
	symOpendir  = "opendir"
	symReaddirR = "readdir_r"
	symRealpath = "realpath"
)
