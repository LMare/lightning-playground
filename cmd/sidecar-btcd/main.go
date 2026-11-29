package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	sidecar "github.com/Lmare/lightning-playground/sidecar"
	"github.com/Lmare/lightning-playground/sidecar/miner"
)

const namespace = "lightning-playground"
const secretBtcd = "btcd-credentials"
const mountedBtcdVol = "/root/.btcd/"
const certName = "rpc.cert"

// btcdRetry is how often the miner checks again for a btcd that is not ready.
const btcdRetry = 2 * time.Second

func main() {
	// With a "mine" argument, this is a long-running sidecar mining blocks on the simnet. With
	// no argument, it keeps being the one-shot initContainer that shares the btcd cert.
	if len(os.Args) > 1 && os.Args[1] == "mine" {
		runMiner()
		return
	}

	fmt.Println("[Sidecar btcd] Starting")
	readBtcdCertAsSecretAndPatch()
	fmt.Println("[Sidecar btcd] Complete")
}

// runMiner wires the miner package's pieces together and runs the mining loop until SIGTERM/
// SIGINT, so a restart loop on a normal container exit is avoided even when mining is disabled.
func runMiner() {
	cfg, err := miner.LoadConfig(os.LookupEnv)
	if err != nil {
		log.Fatalf("[Sidecar btcd mine] invalid configuration: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	// the miner may start before btcd: wait for its certificate, written by btcd on its first start
	// with docker compose
	var node *miner.RPCClient
	if !miner.WaitFor(ctx, "the btcd certificate", btcdRetry, func(context.Context) (err error) {
		node, err = miner.NewRPCClient(cfg)
		return err
	}) {
		return
	}

	var ann miner.Announcer = miner.NoopAnnouncer{}
	if cfg.NATSURL != "" {
		natsAnn, err := miner.NewNATSAnnouncer(cfg.NATSURL)
		if err != nil {
			log.Fatalf("[Sidecar btcd mine] failed to connect to NATS: %v", err)
		}
		ann = natsAnn
	}

	log.Printf("[Sidecar btcd mine] starting, interval=%s bootstrap=%d rpc=%s nats=%t", cfg.Interval, cfg.BootstrapHeight, cfg.RPCURL, cfg.NATSURL != "")
	// the bootstrap needs btcd to answer, or it would be skipped until the next restart
	if cfg.BootstrapHeight > 0 && !miner.WaitFor(ctx, "btcd", btcdRetry, func(ctx context.Context) error {
		_, err := node.BlockCount(ctx)
		return err
	}) {
		return
	}
	miner.Start(ctx, cfg, node, ann)
	log.Println("[Sidecar btcd mine] stopped")
}

// Read the btcd cert and share it
func readBtcdCertAsSecretAndPatch() {
	fmt.Println("[Sidecar btcd] readBtcdCertAsSecretAndPatch...")
	callback := &sidecar.Callback{
		Context: map[string]interface{}{
			"namespace":        namespace,
			"secretName":       secretBtcd,
			"mountedVolume":    mountedBtcdVol,
			"filePathInVolume": certName,
		},
		Chain: []func(*sidecar.Callback) error{
			sidecar.ReadFileAsSecret,
			sidecar.PatchSecret,
		},
	}
	if err := callback.CallNext(); err != nil {
		fmt.Println("[Sidecar btcd] readBtcdCertAsSecretAndPatch... Failed !")
		panic("error on readBtcdCertAsSecretAndPatch : %s" + err.Error())
	}
	fmt.Println("[Sidecar btcd] readBtcdCertAsSecretAndPatch... Done !")
}
