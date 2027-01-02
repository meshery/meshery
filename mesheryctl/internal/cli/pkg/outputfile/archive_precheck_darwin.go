package outputfile

import "os"

func checkExistingArchiveBeforeStaging(f *os.File) error { return checkArchiveACL(f) }
