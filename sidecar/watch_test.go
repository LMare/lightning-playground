package sidecar

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const waitFor = 5 * time.Second

// new-user-node case 16
func TestWatchFilePattern_MissingDirectoryIsAnError(t *testing.T) {
	c := &Callback{Context: map[string]interface{}{
		"basePath": filepath.Join(t.TempDir(), "does-not-exist"),
		"pattern":  "*.macaroon",
	}}

	assert.Error(t, WatchFilePattern(c))
}

// new-user-node case 16
func TestWatchFilePattern_CallsTheChainForAMatchingFile(t *testing.T) {
	base := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(base, "x"), 0o755))
	seen := make(chan string, 16)
	c := &Callback{
		Context: map[string]interface{}{"basePath": base, "pattern": "*.macaroon"},
		Chain: []func(*Callback) error{func(c *Callback) error {
			path, _ := c.Context["filePath"].(string)
			select {
			case seen <- path:
			default:
			}
			return nil
		}},
	}
	require.NoError(t, WatchFilePattern(c))

	target := filepath.Join(base, "x", "admin.macaroon")
	require.NoError(t, os.WriteFile(filepath.Join(base, "x", "other.txt"), []byte("no"), 0o600))
	require.NoError(t, os.WriteFile(target, []byte("mac"), 0o600))

	select {
	case got := <-seen:
		assert.Equal(t, target, got)
	case <-time.After(waitFor):
		t.Fatal("the chain was not called for the new macaroon")
	}
}

func secretNamed(name string, data string) *v1.Secret {
	return &v1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns"},
		Data:       map[string][]byte{"lnd-4.tls.cert": []byte(data)},
	}
}

// new-user-node case 17
func TestWatchSecretModified_AppliesChangesAndWatchesAgain(t *testing.T) {
	first, second := watch.NewFake(), watch.NewFake()
	var mu sync.Mutex
	watches := 0
	client := fake.NewSimpleClientset()
	client.PrependWatchReactor("secrets", func(k8stesting.Action) (bool, watch.Interface, error) {
		mu.Lock()
		defer mu.Unlock()
		watches++
		if watches == 1 {
			return true, first, nil
		}
		return true, second, nil
	})
	applied := make(chan string, 16)
	c := &Callback{
		Context: map[string]interface{}{"namespace": "ns", "secretName": "lnd-credentials", "clientset": client},
		Chain: []func(*Callback) error{func(c *Callback) error {
			secret, ok := c.Context["secret"].(*v1.Secret)
			require.True(t, ok)
			applied <- string(secret.Data["lnd-4.tls.cert"])
			return nil
		}},
	}
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-applied:
			assert.Equal(t, want, got)
		case <-time.After(waitFor):
			t.Fatalf("the secret %q was not applied", want)
		}
	}

	require.NoError(t, WatchSecretModified(c))

	first.Add(runtime.Object(secretNamed("lnd-credentials", "added")))
	expect("added") // the current object a new watch starts with
	first.Modify(secretNamed("lnd-credentials", "modified"))
	expect("modified")

	first.Stop() // the API server ends the watch
	second.Modify(secretNamed("lnd-credentials", "after-reconnect"))
	expect("after-reconnect")
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, 2, watches, "watched again once")
}
