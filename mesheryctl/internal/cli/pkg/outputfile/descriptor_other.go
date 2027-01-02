//go:build !linux

package outputfile

func isProcDescriptorDir(string) bool { return false }
