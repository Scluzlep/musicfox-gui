//go:build !darwin || ios

package coresvc

func RunCoreMain(args []string) int {
	return RunCLI(args)
}
