//go:build !windows && (!unix || android)

package coresvc

func acquireCoreSingletonMutex(_ string) (release func(), alreadyExists bool, err error) {
	return func() {}, false, nil
}
