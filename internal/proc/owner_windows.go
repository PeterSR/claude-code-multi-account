package proc

import "os"

func ownerOf(os.FileInfo) (uid int, ok bool) { return 0, false }
