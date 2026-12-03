
# Lightning Playground


[![CI](https://github.com/LMare/lightning-playground/actions/workflows/ci.yml/badge.svg)](https://github.com/LMare/lightning-playground/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/LMare/lightning-playground/branch/master/graph/badge.svg)](https://codecov.io/gh/LMare/lightning-playground)



Personnal projet as playground to discover and improve skill on  :

Stack :
  - Golang
  - gRPC (use & extend gRPC API)
  - Lnd
  - HTMX
  - SSE
  - Makefile
  - dockerfile
  - docker compose / bake
  - CI
  - Kubernetes / HELM
  - monitoring : Prometheus + Grafana (dashboard/panel for metrics)

TODO :
  - Warehouse + ELT : Stack identified : DuckDB + dbt + Perfect (Airflow in a second time ?)
  - archi hexagonal to complete TI for test cover
  - monitoring (alerts)
  - monitoring (logs)
  - Define NetworkPolicies to restrict communication paths (ingress ↔ api ↔ LND ↔ btcd) ?
  - infra as code (Terraform + kubernetes with Kind) ?
  - LLM


---------------------------------------------------------------------------------------------


## Prupose
Be able to do a little web application to interract with and a lightning serveur running on simnet

## Disclaimer
This is an educational playground for the simnet test network. It is not for real funds: do not run it on mainnet or with bitcoin of value (this is a recommendation, not a license restriction: the MIT License governs use). It has a basic authentication (accounts, sessions, same-origin check on writes), but no rate limiting and no security review. The software is provided "as is", without warranty of any kind (see [LICENSE](LICENSE)).

## Checking the prerequis
```bash
make check-deps
```

The application can be launch with `docker compose` or `Kubernetes (kind)` 

**Kubernetes (kind): raise the inotify limits of the host.** Every lnd pod runs sidecars that watch files, and kind shares the limits of your machine. With the default `fs.inotify.max_user_instances=128`, pods that start together can run out of inotify instances and their sidecar waits (it retries with a growing delay and logs `Retry ... too many open files`). `make check-deps` prints a warning when the limit is below 512. Set it once and keep it across reboots:
```bash
sudo tee /etc/sysctl.d/99-lightning-playground.conf <<'EOF'
fs.inotify.max_user_instances=512
fs.inotify.max_user_watches=524288
EOF
sudo sysctl --system
```


## Lauch the app

```bash
# Docker compose
docker buildx bake
docker compose up -d
# Kubernetes
make all
```
Go to : http://localhost:3000/ (docker compose)

Go to : http://lightning-playground.local/ (Kubernetes)

The api serves the web interface itself (no separate frontend service). Its app port (8080) is published as `3000` by docker compose and routed by the `app-ingress`; the ops port (9090: `/health`, `/ready`, `/metrics`) is cluster-internal and not published.

**Upgrading an existing deployment to the official LND image (one-way):** back up the LND volumes first, see [Upgrading LND (one-way)](#upgrading-lnd-one-way), before any `make deploy` or `docker compose up`.

**Upgrading an existing Kubernetes cluster (one time):** the `frontend` deployment, service and ingress were removed. `kubectl apply -R` does not delete removed resources, so run once:
```bash
kubectl delete deploy/frontend svc/frontend ingress/frontend-ingress -n lightning-playground
```

**Upgrading an existing Kubernetes cluster (one time, NATS):** the SSE notifications go through a NATS server (`kubernetes/manifests/nats/`, deployed with the manifests, not with Helm). Earlier attempts installed a Helm release named `nats`, in the `lightning-playground` namespace and in `nats-lab`. `kubectl apply -R` does not remove them. If they exist, run once, before `make deploy` (the commands delete resources):
```bash
helm uninstall nats -n lightning-playground
helm uninstall nats -n nats-lab
kubectl delete ns nats-lab
```
Then load the NATS image in kind and redeploy: `make load-images` and `make deploy`.

**Upgrading an existing Kubernetes cluster (one time, `backend` renamed to `api`):** the deployment, service, service account, ServiceMonitor and Grafana dashboard ConfigMap were renamed. `kubectl apply -R` does not delete them, so the old `backend` pod would keep running next to `api` and Prometheus would scrape both. Run once:
```bash
kubectl delete deploy/backend svc/backend sa/backend-service-account -n lightning-playground
kubectl delete servicemonitor/backend-monitor -n monitoring
kubectl delete configmap/lightning-playground-backend-dashboard -n monitoring
```
Then rebuild and load the images under their new names (`lightning-playground-api` and `lightning-playground-sidecar-api`) and redeploy:
```bash
docker buildx bake api sidecars
make load-images
make deploy
```
If your local `.env` still sets `BACKEND_PORT`, `BACKEND_OPS_PORT` or `BACKEND_URL`, rename them to `API_PORT` and `API_OPS_PORT` (`BACKEND_URL` no longer exists). The old keys are silently ignored and the defaults (8080, 9090) are used.

Grafana (Kubernetes) : 
| Clé      | Valeur |
|----------|--------|
| URL      | https://grafana.lightning-playground.local/d/admzlxj/lightning-playground-api-dashboard?orgId=1&from=now-30m&to=now&timezone=browser&refresh=5s |
| Login    | `admin` |
| Password | `kubectl get secret -n monitoring monitoring-grafana -o jsonpath="{.data.admin-password}" \| base64 --decode` |


### Accounts
Every page needs an account. A fresh install has none: the first visit shows the `/setup` page, which creates the admin account. It asks for a setup code printed in the api log (valid 24h; restart the api to get a new one):
```bash
# Docker compose
docker compose logs api | grep "SETUP REQUIRED"
# Kubernetes (each api pod logs its own code, any of them works)
kubectl logs -n lightning-playground -l app=api -c api --tail=-1 | grep "SETUP REQUIRED"
```
The admin sees and drives every node, and is assigned `BOOTSTRAP_NODE` (default `lnd-0`), for good: this assignment cannot be changed. In the "Users" page the admin creates the other accounts and assigns them a node: a user only sees and drives that node. Everyone changes their own password from the menu entry with their username.

The session cookie is marked `Secure` according to `COOKIE_SECURE`: `auto` (default, when the request came over HTTPS), `true` or `false` (set by docker compose).

**Upgrading from a version without accounts:** the demo `users` table, the "Persons" page and `/api/v1/users` were removed, and every `/api/v1` call now needs a session cookie.

### First launch
A fresh install needs no wallet or mining command:

1. Deploy (see [Lauch the app](#lauch-the-app)). At start, the miner mines the chain up to 1500 blocks (`MINER_BOOTSTRAP_HEIGHT`), which activates taproot.
2. Read the setup code in the api log:
```bash
# Docker compose
docker compose logs api | grep "SETUP REQUIRED"
# Kubernetes
kubectl logs -n lightning-playground -l app=api -c api --tail=-1 | grep "SETUP REQUIRED"
```
3. Open `/setup`, enter the code and choose the admin username and password.
4. On the next page ("Your node", `/setup/node`), choose the wallet password of `lnd-0`, the node of the admin. Its wallet is restored from the bootstrap seed, so it owns the mining rewards. The node then scans the chain before it becomes usable (about half a minute for 1500 blocks, longer on an older chain). The page then shows its balance.

You will need at least 2 nodes with a wallet to open channels and pay invoices. For the other nodes, a node without a wallet is shown as "No wallet" in the node list: click its 🆕 button to create one from the app. The app shows the 24-word seed once, in a dialog: write it down, it is not stored anywhere and cannot be shown again.

#### The bootstrap seed is public (simnet only)
`BOOTSTRAP_WALLET_SEED` is committed in this repository (`.env` and `kubernetes/manifests/api/api-bootstrap-secret.yaml`): **anyone can read it and spend what its wallet holds**. It is acceptable on simnet only, where the coins are worthless. Never use it, or this setup, with another network.

btcd mines to the first `np2wkh` address of this seed (`--miningaddr` in `docker-compose.yml`, `MINING_ADDR` in `kubernetes/manifests/btcd/btcd-statefulset.yaml`). The seed and the address only work together: see [Regenerate the bootstrap seed](#regenerate-the-bootstrap-seed) to use your own. While a seed is configured, the app never creates a random wallet on `BOOTSTRAP_NODE`. With an empty `BOOTSTRAP_WALLET_SEED`, `lnd-0` gets a normal new wallet and the mining rewards do not reach it.

#### Upgrading a deployment that already has wallets
The mining address changed, and an existing `lnd-0` wallet does not come from the bootstrap seed: after this upgrade, new blocks no longer pay it. Choose one, **before** `make deploy` or `docker compose up`:
- keep your wallets: set the mining address back to your own (`--miningaddr` / `MINING_ADDR`) and empty `BOOTSTRAP_WALLET_SEED` (in `.env`, and in `api-bootstrap-secret.yaml` on Kubernetes);
- or start from a fresh environment, which **destroys the wallets, channels and chain**: `docker compose down -v` (Docker compose), or `make delete-cluster` then `make all` (Kubernetes).


### Unlock the wallet
The wallet can be unlocked from the app: click the 🔓 button of a locked node in the node list and enter the password. The node list and the node panel then refresh by themselves; a node that is not usable (locked, without wallet, starting, unreachable) shows a panel with the action to take and a Refresh button. The `lncli` procedure below still works, but the app does not notice a change made outside it: use Refresh.

After each up of the lnd containers, the wallet must be unlock
```bash
# Docker compose
docker exec -it lightning-playground-lnd-0-1 lncli --network=simnet unlock
docker exec -it lightning-playground-lnd-1-1 lncli --network=simnet unlock
# Kubernetes
kubectl exec -it lnd-0 -n lightning-playground -- lncli --network=simnet unlock
kubectl exec -it lnd-1 -n lightning-playground -- lncli --network=simnet unlock
kubectl exec -it lnd-2 -n lightning-playground -- lncli --network=simnet unlock
```

### Generate a new block
A miner runs next to btcd (the `miner` container of the `btcd` pod on Kubernetes, the `btcd-miner` service with docker compose). It mines one block every `MINER_INTERVAL` (default `10m`, both environments) and every connected browser gets an info toast ("New block #N mined"). `MINER_INTERVAL=0` disables it. Change the value in the `btcd-miner` service of `docker-compose.yml`, or in the `miner` container of `kubernetes/manifests/btcd/btcd-statefulset.yaml`.

To mine a block sooner, run this cmd:
```bash
# Docker compose
docker exec -it lightning-playground-btcd-1 btcctl --simnet generate 1
# Kubernetes
kubectl exec -it btcd-0 -n lightning-playground -- btcctl --simnet generate 1
```
A block mined by hand is not announced.

At start, the miner also mines the blocks missing to reach `MINER_BOOTSTRAP_HEIGHT` (`1500` in both environments; unset or `0` disables it). It goes by the height of the chain, so a restart never mines more. These blocks are not announced.


## Stop the app
```bash
# Docker compose
docker-compose down
# Kubernetes
docker stop lightning-playground-control-plane
```

## Using the application

![Lightning-Playground](https://github.com/LMare/lightning-playground/blob/master/Lightning-Playground.png)


Steps :
 1. Connect a peer with the URI of another node: "Connect peer" button next to the channel list. The admin can give a name to a peer ("Label a peer" button): the name is shown in the channel list instead of the shortened key, and suggested in the peer fields.
 2. Create channels with a peer: "New channel" button next to the channel list.
    After creating the channel to pass it in `active` state, generate some blocs with :
```bash
# Docker compose
docker exec -it lightning-playground-btcd-1 btcctl --simnet generate 10
# Kubernetes
kubectl exec -it btcd-0 -n lightning-playground -- btcctl --simnet generate 1
```
  3. Generate an invoice
  4. Import the invoice on another node and pay-it
  5. List the channels of a node (open and pending) in the "Channels" section and close one of them:
     cooperatively by default, or by force (the funds then stay locked for the CSV delay).
     A closing channel only completes once blocks are mined: since LND 0.21 a close needs 3 to 6 confirmations (depending on the channel capacity), so mine at least 6 blocks:
```bash
# Docker compose
docker exec -it lightning-playground-btcd-1 btcctl --simnet generate 6
# Kubernetes
kubectl exec -it btcd-0 -n lightning-playground -- btcctl --simnet generate 6
```
  6. Check the balance of a node in the "Balance" section: on-chain confirmed, unconfirmed and total, then the channel balances (local, remote, pending open, in-flight HTLCs). Each amount in sat also shows an approximate BTC value (2 decimals).
     The balance is refreshed when a node is selected, after a channel is opened or closed, or with the ↻ button. The wallet must be unlocked.
  7. Look at the "Channel graph" page to see the nodes you can access and the channels between them, with their capacity, state and, where you can see them, the balance on each side: a payment can only follow channels whose sending side holds enough balance. A user sees the balances of their own node's channels only.

### Fake mailbox (invite and password reset)
The api sends mails (invitation link, password reset link) to **Mailpit**, a fake SMTP server: nothing is delivered anywhere, you read the mails in its web inbox. It is for simnet only: the api refuses to start if `SMTP_ADDR` is set while `LND_NETWORK` is not `simnet`. Mails are kept in memory, a restart of Mailpit empties the inbox (use "Resend invite").

Open the inbox:
```bash
# Docker compose: published on this machine only
xdg-open http://localhost:8025
# Kubernetes: not behind the ingress, use a port-forward
kubectl -n lightning-playground port-forward svc/mailpit 8025:8025
# then open http://localhost:8025
```

Try it by hand:
 1. Invite: as admin, on the "Users" page create a user with an email and no password. Open the inbox, follow the link (`/set-password?token=...`), choose a password, then log in. The "Resend invite" button sends a new link (the previous one stops working).
 2. Reset: on `/login` click "Forgot password?", give the email of an account. The page answers the same whether the email is known or not. Open the inbox and follow the link (valid 1 hour, single use). Setting the password ends the sessions of that account.
 3. Own email: on "Account", a signed-in user sets or clears their email (the current password is asked).

### Adding an lnd node
On Kubernetes the admin adds a node from the "Users" page ("Add a node"): the api scales the `lnd` StatefulSet by one, up to `MAX_LND_NODES` (default 8, set in `kubernetes/manifests/api/api-deployment.yaml`, the admin's node included). The new node (`lnd-4`, ...) is "starting" until its certificate reaches the api, about a minute; the page updates by itself. It can then be given to a user, who creates its wallet at first login. A node whose wallet was created by a former owner is listed apart ("Has a wallet"), it holds their funds.

With docker compose the nodes are fixed (`lnd-0`, `lnd-1`): the page says so and no node can be added.

By hand, on Kubernetes:
```bash
kubectl scale statefulset lnd --replicas=5
```
**Never scale `lnd` down:** the highest ordinal, the newest user's node, is removed first. The manifest has no `replicas`, so `make deploy` and `make refresh-new-version` keep the current count; they run `make ensure-lnd-nodes`, which only scales up, to the highest of `LND_MIN_NODES` (default 4), the current count and the number of `lnd-data-lnd-N` volumes. A scale to 0 (see the LND upgrade) is therefore undone by the next deploy, with every node and its data.

**Upgrading an existing cluster (one time):** a StatefulSet previously applied with `replicas: 4` keeps that field in its last applied configuration, and the first `kubectl apply` would scale back to 4. Before the first deploy with this version, remove it: `kubectl apply edit-last-applied statefulset/lnd -n lightning-playground` and delete the `replicas` line (or start from a fresh environment). If you miss it, `make ensure-lnd-nodes` scales back up from the volumes and nothing is lost.

**Note: the first deploy restarts the lnd nodes.** Removing `replicas` from the manifest changes the StatefulSet apply, and the lnd pods can restart once (brief downtime, wallets must be unlocked again if they are not auto-unlocked). Do the `edit-last-applied` step above first to avoid scaling back to 4 in between, and run the deploy at a quiet time.

## Regenerate the bootstrap seed
To replace the public seed of the repository with your own (still simnet only), generate a seed and its first address with a throwaway btcd and LND, on an isolated Docker network, from the repository root:
```bash
( set -a; . ./.env; set +a
  docker network create --internal lp-seed
  docker run -d --name lp-seed-btcd --network lp-seed --network-alias btcd --hostname btcd -v lp-seed-btcd:/root/.btcd \
    btcsuite/btcd:$BTCD_VERSION --simnet --rpcuser=user --rpcpass=pass --rpclisten=0.0.0.0:18556
  until docker exec lp-seed-btcd test -s /root/.btcd/rpc.cert; do sleep 1; done
  docker run -d --name lp-seed-lnd --network lp-seed -v lp-seed-btcd:/root/.btcd:ro \
    lightninglabs/lnd:$LND_TAG --bitcoin.active --bitcoin.simnet --bitcoin.node=btcd \
    --btcd.rpchost=btcd:18556 --btcd.rpcuser=user --btcd.rpcpass=pass )
# answer: any wallet password (twice), "n" (new seed), no cipher seed passphrase (press Enter). Note the 24 words.
docker exec -it lp-seed-lnd lncli --network=simnet create
# repeat until the node answers, and note the address
docker exec lp-seed-lnd lncli --network=simnet newaddress np2wkh
# remove everything
docker rm -f -v lp-seed-lnd lp-seed-btcd && docker volume rm lp-seed-btcd && docker network rm lp-seed
```
Then change the four values together:

| Value | File |
|---|---|
| the 24 words (`BOOTSTRAP_WALLET_SEED`) | `.env` |
| the 24 words (`BOOTSTRAP_WALLET_SEED`) | `kubernetes/manifests/api/api-bootstrap-secret.yaml` |
| the address (`--miningaddr`) | `docker-compose.yml` |
| the address (`MINING_ADDR`) | `kubernetes/manifests/btcd/btcd-statefulset.yaml` |

Start from a fresh environment afterwards (the wallet of `lnd-0` and the rewards already mined belong to the former seed). If the two do not match, the `/setup/node` page warns that the mining rewards are not reaching the node.

## Note :
The app runs the official [`lightninglabs/lnd`](https://hub.docker.com/r/lightninglabs/lnd) image (v0.21.8-beta, tag `LND_TAG` in `.env` and image of `kubernetes/manifests/lnd/lnd-statefulset.yaml`).
The alias and the color of a node are changed through the official gRPC call `peersrpc.Peers/UpdateNodeAnnouncement`. LND keeps them across restarts as long as `--alias` and `--color` are not set, so do not add these flags.

## Upgrading LND (one-way)

For an existing deployment running the former custom image `LMare/lnd:v0.20.0-beta-custom`. LND 0.21 migrates the node databases: **there is no downgrade without restoring a backup**, so the backup (step 3 on Kubernetes, step 1 with Docker compose) is mandatory. Do all the steps in order, and do not run `make deploy`, `make refresh-new-version` or `docker compose up` on the new version before the backup is done.

The command blocks are for `bash`. Paste each backup or restore block as a whole: it runs in a subshell, and on failure it ends with a non-zero status and a `FAILED` or `nothing was deleted` message, without closing your terminal. The archives are written outside the repository, in `~/lnd-backups/`. They contain the wallets and macaroons: keep them private.

### Kubernetes (kind)

1. Before the upgrade, for each node (`lnd-0` to `lnd-3`; the wallet must be unlocked for `getinfo`), note `version`, `identity_pubkey`, `alias`, `color` and the channel counts:
```bash
kubectl exec lnd-0 -n lightning-playground -c lnd -- lncli --network=simnet getinfo
```
A node without a wallet (no `wallet.db`, currently `lnd-3`) cannot answer `getinfo` and cannot be unlocked unless a wallet is created (see [First launch](#first-launch)). Without a wallet, skip `getinfo`, the unlock and the wallet checks for that node. Its volume is still backed up.

Record the images that are running (the rollback needs the previous tags, which may differ from the manifests of the repository) and list the volumes:
```bash
kubectl get deploy/api sts/lnd -n lightning-playground -o wide
kubectl get pvc -n lightning-playground
```
Steps 3 and 7 cover the volumes `lnd-data-lnd-0` to `lnd-data-lnd-3`. If there are other `lnd-data-lnd-N` volumes (for example `lnd-data-lnd-4`, left by a former scale up), add their numbers to the `set --` line of both steps: otherwise a later scale up would migrate them without a backup.

Check the data size and the free disk space (the migration needs room):
```bash
kubectl exec lnd-0 -n lightning-playground -c lnd -- du -sh /root/.lnd
docker exec lightning-playground-control-plane df -h /var/local-path-provisioner
```
2. Stop all the nodes together, then wait until the pods are gone. Continue only if it prints `LND STOPPED`:
```bash
kubectl scale statefulset lnd -n lightning-playground --replicas=0 \
  && kubectl wait --for=delete pod -l app=lnd -n lightning-playground --timeout=180s \
  && echo "LND STOPPED" \
  || { echo "LND NOT STOPPED: do not continue"; false; }
```
3. Back up all the volumes at the same moment. Each archive is written to a `.part` file and checked; the archives get their final name only if all of them succeed. An existing archive is never overwritten: if a former backup is there, move it away first and keep it (`mv ~/lnd-backups/kind ~/lnd-backups/kind-old`). Keep the image `LMare/lnd:v0.20.0-beta-custom` on your machine for a rollback.
```bash
(
  set -- 0 1 2 3   # one number per lnd volume, same list as in step 7
  NS=lightning-playground
  NODE=lightning-playground-control-plane
  B="$HOME/lnd-backups/kind"
  umask 077
  mkdir -p "$B" || { echo "BACKUP FAILED: cannot create $B"; exit 1; }
  PODS=$(kubectl get pod -l app=lnd -n $NS -o name) && [ -z "$PODS" ] \
    || { echo "BACKUP FAILED: LND is not stopped (step 2)"; exit 1; }
  for i in "$@"; do
    [ ! -e "$B/lnd-$i-backup.tgz" ] \
      || { echo "BACKUP FAILED: $B/lnd-$i-backup.tgz already exists and is not overwritten"; exit 1; }
  done
  FAILED=no
  for i in "$@"; do
    PART="$B/lnd-$i-backup.tgz.part"
    PV=$(kubectl get pvc lnd-data-lnd-$i -n $NS -o jsonpath='{.spec.volumeName}') && [ -n "$PV" ] \
      && DIR=$(kubectl get pv "$PV" -o jsonpath='{.spec.local.path}{.spec.hostPath.path}') && [ -n "$DIR" ] \
      && docker exec $NODE tar czf - -C "$DIR" . > "$PART" \
      && tar tzf "$PART" ./tls.cert > /dev/null \
      && echo "lnd-$i: archive checked" \
      || { echo "lnd-$i: FAILED"; FAILED=yes; }
  done
  [ $FAILED = no ] || { echo "BACKUP FAILED: do not upgrade"; exit 1; }
  for i in "$@"; do
    mv "$B/lnd-$i-backup.tgz.part" "$B/lnd-$i-backup.tgz" || { echo "BACKUP FAILED: do not upgrade"; exit 1; }
  done
  ls -lh "$B"
  echo "ALL $# BACKUPS OK"
)
```
4. **Only if step 3 ended with `ALL 4 BACKUPS OK`** (one per volume of the list), build and roll out. This bumps the version, builds the api and the sidecars, loads the images (including `lightninglabs/lnd:v0.21.8-beta`) and deploys, which restarts the 4 lnd replicas on the new image:
```bash
make refresh-new-version
```
5. Follow the logs of each node and unlock each existing wallet from the app. Expect `version 0.21.8-beta`, the migrations applied after the unlock, and no `refusing to revert` error.
```bash
kubectl logs lnd-0 -n lightning-playground -c lnd -f
```
6. Check:
   - M1: every node starts and reports 0.21.8 in its logs, and every node with a wallet unlocks from the app;
   - M2: the pubkeys and the channels are unchanged;
   - M3: changing the alias and the color from the node page updates the node list and the node info;
   - M4: the alias and the color survive `kubectl delete pod lnd-0 -n lightning-playground` followed by an unlock;
   - M5: saving unchanged alias and color again shows ✅;
   - M6: a wrong unlock password still shows the "wrong password" error;
   - M7: opening a channel, creating an invoice, paying it and closing cooperatively (mine at least 6 blocks) still work.
7. Rollback, only if one of M1 to M5 fails. Restore **all** the volumes, never a subset: restoring a single node would replay an old channel state against its peers. This deletes the current content of the volumes. Nothing is deleted unless LND is stopped, every archive is valid and every volume directory is found.
```bash
(
  set -- 0 1 2 3   # same list as in step 3
  NS=lightning-playground
  NODE=lightning-playground-control-plane
  B="$HOME/lnd-backups/kind"
  kubectl scale statefulset lnd -n $NS --replicas=0 \
    && kubectl wait --for=delete pod -l app=lnd -n $NS --timeout=180s \
    || { echo "LND is not stopped: nothing was deleted"; exit 1; }
  DIRS=()
  for i in "$@"; do
    tar tzf "$B/lnd-$i-backup.tgz" ./tls.cert > /dev/null \
      || { echo "lnd-$i: backup missing or invalid: nothing was deleted"; exit 1; }
    PV=$(kubectl get pvc lnd-data-lnd-$i -n $NS -o jsonpath='{.spec.volumeName}') && [ -n "$PV" ] \
      && DIR=$(kubectl get pv "$PV" -o jsonpath='{.spec.local.path}{.spec.hostPath.path}') && [ -n "$DIR" ] \
      && docker exec $NODE test -d "$DIR" \
      || { echo "lnd-$i: volume directory not found: nothing was deleted"; exit 1; }
    DIRS[$i]="$DIR"
  done
  for i in "$@"; do
    docker exec $NODE find "${DIRS[$i]}" -mindepth 1 -delete \
      && docker exec -i $NODE tar xzf - -C "${DIRS[$i]}" < "$B/lnd-$i-backup.tgz" \
      && echo "lnd-$i: restored" \
      || { echo "lnd-$i: RESTORE FAILED: do not restart any node, fix the cause and run this block again"; exit 1; }
  done
  echo "ALL $# NODES RESTORED"
)
```
**Restart no node before the block ends with `ALL 4 NODES RESTORED`** (one per volume of the list). Then set the image of `kubernetes/manifests/lnd/lnd-statefulset.yaml` back to `LMare/lnd:v0.20.0-beta-custom`, and the api and sidecar images of this manifest and of `kubernetes/manifests/api/api-deployment.yaml` back to the tags recorded in step 1. If the cluster no longer has an old image, load it (`kind load docker-image <image> --name lightning-playground`). Apply both manifests with `kubectl apply -f`. The blocks mined since the backup stay on btcd: in simnet the nodes rescan them, and channels closed on chain in the meantime show as closed.

### Docker compose

`docker compose up` with the new image applies the same one-way migration. Run these commands from the repository root. The volume names below assume the default project name `lightning-playground` (check with `docker volume ls`).

1. Stop the containers and back up the three LND volumes. The archives get their final name only if all of them succeed, and an existing archive is never overwritten (move a former backup away first: `mv ~/lnd-backups/compose ~/lnd-backups/compose-old`):
```bash
(
  B="$HOME/lnd-backups/compose"
  umask 077
  mkdir -p "$B" || { echo "BACKUP FAILED: cannot create $B"; exit 1; }
  docker compose stop || { echo "BACKUP FAILED: the containers are not stopped"; exit 1; }
  for v in lnd-0 lnd-1 tower; do
    [ ! -e "$B/$v.tgz" ] || { echo "BACKUP FAILED: $B/$v.tgz already exists and is not overwritten"; exit 1; }
  done
  FAILED=no
  for v in lnd-0 lnd-1 tower; do
    VOL="lightning-playground_${v}_data"
    # "volume inspect" first: "docker run -v" would silently create a missing volume
    docker volume inspect "$VOL" > /dev/null \
      && docker run --rm -v "$VOL":/d:ro alpine tar czf - -C /d . > "$B/$v.tgz.part" \
      && tar tzf "$B/$v.tgz.part" ./tls.cert > /dev/null \
      && echo "$v: archive checked" \
      || { echo "$v: FAILED"; FAILED=yes; }
  done
  [ $FAILED = no ] || { echo "BACKUP FAILED: do not upgrade"; exit 1; }
  for v in lnd-0 lnd-1 tower; do
    mv "$B/$v.tgz.part" "$B/$v.tgz" || { echo "BACKUP FAILED: do not upgrade"; exit 1; }
  done
  ls -lh "$B"
  echo "ALL 3 BACKUPS OK"
)
```
2. **Only if step 1 ended with `ALL 3 BACKUPS OK`**, record the commit deployed before the upgrade, then update the checkout to the new version, build and start it:
```bash
git rev-parse HEAD | tee "$HOME/lnd-backups/compose/former-commit.txt"
# update the checkout to the new version here (git pull, or git checkout of the new commit)
docker buildx bake && docker compose up -d
```
3. Rollback. Restore the three volumes, never a subset. This deletes their current content; nothing is deleted unless the containers are stopped, the three archives are valid and the three volumes exist:
```bash
(
  B="$HOME/lnd-backups/compose"
  docker compose stop || { echo "the containers are not stopped: nothing was deleted"; exit 1; }
  for v in lnd-0 lnd-1 tower; do
    tar tzf "$B/$v.tgz" ./tls.cert > /dev/null \
      && docker volume inspect "lightning-playground_${v}_data" > /dev/null \
      || { echo "$v: backup or volume missing or invalid: nothing was deleted"; exit 1; }
  done
  for v in lnd-0 lnd-1 tower; do
    VOL="lightning-playground_${v}_data"
    docker run --rm -v "$VOL":/d alpine find /d -mindepth 1 -delete \
      && docker run --rm -i -v "$VOL":/d alpine tar xzf - -C /d < "$B/$v.tgz" \
      && echo "$v: restored" \
      || { echo "$v: RESTORE FAILED: do not start the containers, fix the cause and run this block again"; exit 1; }
  done
  echo "ALL 3 VOLUMES RESTORED"
)
```
**Start nothing before the block ends with `ALL 3 VOLUMES RESTORED`.** To keep the new api, set the three LND images of `docker-compose.yml` back to `LMare/lnd:v0.20.0-beta-custom` and run `docker compose up -d`. To get the former api back as well, check out the commit recorded in `~/lnd-backups/compose/former-commit.txt` (`git checkout "$(cat "$HOME/lnd-backups/compose/former-commit.txt")"`; it also restores the former LND images of `docker-compose.yml`), run `docker buildx bake api sidecars`, then `docker compose up -d`.

## License

This project is released under the MIT License, see the [LICENSE](LICENSE) file.

### Third-party notices

The protocol definitions in `api/gRPC/*.proto` are vendored from [LND](https://github.com/lightningnetwork/lnd), and the Go stubs generated from them (`*.pb.go`) derive from them. LND is released under the MIT License, Copyright (C) 2015-2022 Lightning Labs and The Lightning Network Developers. The full notice and permission text is in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
