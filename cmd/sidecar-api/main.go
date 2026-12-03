package main

import (
	"context"
	"fmt"

	sidecar "github.com/Lmare/lightning-playground/sidecar"
)

const namespace = "lightning-playground"
const secretlnd = "lnd-credentials"
const mountedAPIStorage = "/app/nodes-storage"

func main() {
	fmt.Println("[Sidecar api] Starting")
	retry("getLndSecretAndSaveThem", getLndSecretAndSaveThem)
	retry("watchLndSecretModifiedAndSaveThem", watchLndSecretModifiedAndSaveThem)
	fmt.Println("[Sidecar api] Complete -> go to sleep")
	select {}
}

// retry runs a startup step until it succeeds. A step is never fatal: the pod must not restart.
func retry(name string, step func() error) {
	_ = sidecar.Retry(context.Background(), name, step, sidecar.RetryOptions{})
}

// Get the lnd credentials and Store them
func getLndSecretAndSaveThem() error {
	fmt.Println("[Sidecar api] getLndSecretAndSaveThem...")
	callback := &sidecar.Callback{
		Context: map[string]interface{}{
			"namespace":     namespace,
			"secretName":    secretlnd,
			"mountedVolume": mountedAPIStorage,
		},
		Chain: []func(*sidecar.Callback) error{
			sidecar.ReadSecret,
			sidecar.MountedVolumeToBasePath,
			sidecar.SecretToPath,
		},
	}
	if err := callback.CallNext(); err != nil {
		return fmt.Errorf("getLndSecretAndSaveThem: %w", err)
	}
	fmt.Println("[Sidecar api] getLndSecretAndSaveThem... Done !")
	return nil
}

// Watch the lnd credentials and Store them
func watchLndSecretModifiedAndSaveThem() error {
	fmt.Println("[Sidecar api] watchLndSecretModifiedAndSaveThem...")
	callback := &sidecar.Callback{
		Context: map[string]interface{}{
			"namespace":     namespace,
			"secretName":    secretlnd,
			"mountedVolume": mountedAPIStorage,
		},
		Chain: []func(*sidecar.Callback) error{
			sidecar.WatchSecretModified,
			sidecar.MountedVolumeToBasePath,
			sidecar.SecretToPath,
		},
	}
	if err := callback.CallNext(); err != nil {
		return fmt.Errorf("watchLndSecretModifiedAndSaveThem: %w", err)
	}
	fmt.Println("[Sidecar api] watchLndSecretModifiedAndSaveThem... Done !")
	return nil
}
