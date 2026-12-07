package storetest_test

import (
	"testing"

	"rodent.software/paca/artifact"
	"rodent.software/paca/artifact/storetest"
)

func TestLocalStoreConformance(t *testing.T) {
	storetest.Run(t, func(t *testing.T) artifact.Store {
		t.Helper()
		store, err := artifact.NewLocalStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return store
	})
}
