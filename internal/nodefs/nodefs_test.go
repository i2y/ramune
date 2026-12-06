package nodefs

import "testing"

func TestStatFieldsOrder(t *testing.T) {
	s := Stat{Dev: 1, Mode: 2, Nlink: 3, UID: 4, GID: 5, Rdev: 6, Blksize: 7, Ino: 8, Size: 9, Blocks: 10,
		Atim: Timespec{11, 12}, Mtim: Timespec{13, 14}, Ctim: Timespec{15, 16}, Birthtim: Timespec{17, 18}}
	got := s.Fields()
	want := [18]int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18}
	if got != want {
		t.Fatalf("Fields() = %v, want %v", got, want)
	}
}
