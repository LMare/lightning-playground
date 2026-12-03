package main

import (
	"context"
	"fmt"
	"os"

	sidecar "github.com/Lmare/lightning-playground/sidecar"
)

const namespace = "lightning-playground"
const secretBtcd = "btcd-credentials"
const secretLnd = "lnd-credentials"
const mountedLndVol = "/root/.lnd/"
const mountedBtcdVol = "/root/.btcd/"
const macarronPattern = "*.macaroon"
const certName = "tls.cert"

var lndNodeName = os.Getenv("POD_NAME")

func main() {
	fmt.Println("[Sidecar lnd] Starting on " + lndNodeName)
	// Every step is retried until it works: lnd may not have written its cert yet, and the host
	// may be out of inotify instances while many pods start. A panic would only restart the pod.
	retry("pullBtcdSecret", pullBtcdSecret)
	retry("readLndCertAsSecretAndPatch", readLndCertAsSecretAndPatch)
	retry("readLndMacaroonAsSecretAndPatch", readLndMacaroonAsSecretAndPatch)
	retry("watchLndMacaroonAsSecretAndPatch", watchLndMacaroonAsSecretAndPatch)
	retry("watchBtcdSecretModifiedAndSaveThem", watchBtcdSecretModifiedAndSaveThem)
	fmt.Println("[Sidecar lnd] Complete -> go to sleep")
	select {}
}

func retry(name string, step func() error) {
	_ = sidecar.Retry(context.Background(), name, step, sidecar.RetryOptions{})
}

// run executes a chain; a chain is consumed by its run, so each attempt builds a new one.
func run(name string, context map[string]interface{}, chain ...func(*sidecar.Callback) error) error {
	fmt.Println("[Sidecar lnd] " + name + "...")
	callback := &sidecar.Callback{Context: context, Chain: chain}
	if err := callback.CallNext(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	fmt.Println("[Sidecar lnd] " + name + "... Done !")
	return nil
}

// Read the lnd macarron and share it
func readLndMacaroonAsSecretAndPatch() error {
	return run("readLndMacaroonAsSecretAndPatch", map[string]interface{}{
		"namespace":     namespace,
		"secretName":    secretLnd,
		"mountedVolume": mountedLndVol,
		"pattern":       macarronPattern,
		"secretPrefix":  lndNodeName,
	},
		sidecar.MountedVolumeToBasePath,
		sidecar.FindFilesPattern,
		sidecar.FilePathToFilePathInVolume,
		sidecar.ReadFileAsSecret,
		sidecar.PatchSecret,
	)
}

// Read the lnd cert and share it
func readLndCertAsSecretAndPatch() error {
	return run("readLndCertAsSecretAndPatch", map[string]interface{}{
		"namespace":        namespace,
		"secretName":       secretLnd,
		"mountedVolume":    mountedLndVol,
		"filePathInVolume": certName,
		"secretPrefix":     lndNodeName,
	},
		sidecar.ReadFileAsSecret,
		sidecar.PatchSecret,
	)
}

// Get the btcd cert and Store it
func pullBtcdSecret() error {
	return run("pullBtcdSecret", map[string]interface{}{
		"namespace":     namespace,
		"secretName":    secretBtcd,
		"mountedVolume": mountedBtcdVol,
	},
		sidecar.ReadSecret,
		sidecar.MountedVolumeToBasePath,
		sidecar.SecretToPath,
	)
}

// Check Macaroon File Update & send it as secret
func watchLndMacaroonAsSecretAndPatch() error {
	return run("watchLndMacaroonAsSecretAndPatch", map[string]interface{}{
		"namespace":     namespace,
		"secretName":    secretLnd,
		"mountedVolume": mountedLndVol,
		"pattern":       macarronPattern,
		"secretPrefix":  lndNodeName,
	},
		sidecar.MountedVolumeToBasePath,
		sidecar.WatchFilePattern,
		sidecar.IfIsEventOfWriting,
		sidecar.FilePathToFilePathInVolume,
		sidecar.ReadFileAsSecret,
		sidecar.PatchSecret,
	)
}

// Watch the btcd credentials and Store them
func watchBtcdSecretModifiedAndSaveThem() error {
	return run("watchBtcdSecretModifiedAndSaveThem", map[string]interface{}{
		"namespace":     namespace,
		"secretName":    secretBtcd,
		"mountedVolume": mountedBtcdVol,
	},
		sidecar.WatchSecretModified,
		sidecar.MountedVolumeToBasePath,
		sidecar.SecretToPath,
	)
}
