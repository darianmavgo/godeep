package screen

// ResetForRun forgets the raw escape sequences bound by the last run.
func ResetForRun() { rawSeq = rawSeq[:0] }
