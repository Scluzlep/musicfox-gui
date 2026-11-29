//go:build !windows

package main

func acquireCoreSingletonMutex(_ string) (release func(), alreadyExists bool, err error) {
	return func() {}, false, nil
}
