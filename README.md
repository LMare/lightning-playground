
# Lightning Playground


[![CI](https://github.com/LMare/lightning-playground/actions/workflows/ci.yml/badge.svg)](https://github.com/LMare/lightning-playground/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/LMare/lightning-playground/branch/master/graph/badge.svg)](https://codecov.io/gh/LMare/lightning-playground)



This project started as a small Go/HTMX web app interacting with a Lightning Network node on simnet.
It has since grown into a full Kubernetes playground featuring Prometheus/Grafana monitoring and a modern ELT pipeline (Postgres → MinIO → DuckDB → dbt) orchestrated with Prefect.

## Fonctionnal Prupose
Little web application which interract with a network of lightning servers running on simnet to create channel and  send transactions between nodes.

Personnal projet as playground to discover and improve skill on technical aspect :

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


## Checking the prerequis
```bash
make check-deps
```

The application can be launch with `docker compose` or `Kubernetes (kind)` 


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

**Upgrading an existing Kubernetes cluster (one time):** the `frontend` deployment, service and ingress were removed. `kubectl apply -R` does not delete removed resources, so run once:
```bash
kubectl delete deploy/frontend svc/frontend ingress/frontend-ingress -n lightning-playground
```

**Upgrading an existing Kubernetes cluster (one time, NATS):** the SSE notifications go through a NATS server (`kubernetes/manifests/nats/`, deployed with the manifests, not with Helm). Earlier attempts installed a Helm release named `nats`, in the `lightning-playground` namespace and in `nats-lab`. `kubectl apply -R` does not remove them. If they exist, run once, before `make deploy-manifests` (the commands delete resources):
```bash
helm uninstall nats -n lightning-playground
helm uninstall nats -n nats-lab
kubectl delete ns nats-lab
```
Then load the NATS image in kind and redeploy: `make load-images` and `make deploy-manifests`.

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
make deploy-manifests
```
If your local `.env` still sets `BACKEND_PORT`, `BACKEND_OPS_PORT` or `BACKEND_URL`, rename them to `API_PORT` and `API_OPS_PORT` (`BACKEND_URL` no longer exists). The old keys are silently ignored and the defaults (8080, 9090) are used.

Grafana (Kubernetes) : 
| Clé      | Valeur |
|----------|--------|
| URL      | https://grafana.lightning-playground.local/d/admzlxj/lightning-playground-api-dashboard?orgId=1&from=now-30m&to=now&timezone=browser&refresh=5s |
| Login    | `admin` |
| Password | `kubectl get secret -n monitoring monitoring-grafana -o jsonpath="{.data.admin-password}" \| base64 --decode` |


### First launch
To use the lnd fonctionalities, you will need at least 2 lnd nodes with a wallet :
```bash
# Docker compose
docker exec -it lightning-playground-lnd1-1 lncli --network=simnet create
docker exec -it lightning-playground-lnd2-1 lncli --network=simnet create
# Kubernetes
kubectl exec -it lnd-0 -n lightning-playground -- lncli --network=simnet create
kubectl exec -it lnd-1 -n lightning-playground -- lncli --network=simnet create
kubectl exec -it lnd-2 -n lightning-playground -- lncli --network=simnet create
```
The wallet creation is still done with `lncli`. The app only unlocks an existing wallet (see below).

To mine with one of these address do :
```bash
# Docker compose
docker exec -it lightning-playground-lnd1-1 lncli --network=simnet newaddress np2wkh
# Kubernetes
kubectl exec -it lnd-0 -n lightning-playground -- lncli --network=simnet newaddress np2wkh
```
Copy the address then replace the value of `miningaddr` in the service `btcd` of `docker-compose.yml` or `kubernetes/manifests/btcd/btcd-statefulset.yaml`.
And reload the containers
```bash
# Docker compose
docker compose up -d
# Kubernetes
kubectl apply -f btcd-statefulset.yaml -n lightning-playground
kubectl delete pod btcd-0 -n lightning-playground
```

Mine enough block to activate taproot
```bash
# Docker compose
docker exec -it lightning-playground-btcd-1 btcctl --simnet generate 1500
# Kubernetes
kubectl exec -it btcd-0 -n lightning-playground -- btcctl --simnet generate 1500
```

### Unlock the wallet
The wallet can be unlocked from the app: click the 🔓 button of a locked node in the node list and enter the password. The `lncli` procedure below still works.

After each up of the lnd containers, the wallet must be unlock
```bash
# Docker compose
docker exec -it lightning-playground-lnd1-1 lncli --network=simnet unlock
docker exec -it lightning-playground-lnd2-1 lncli --network=simnet unlock
# Kubernetes
kubectl exec -it lnd-0 -n lightning-playground -- lncli --network=simnet unlock
kubectl exec -it lnd-1 -n lightning-playground -- lncli --network=simnet unlock
kubectl exec -it lnd-2 -n lightning-playground -- lncli --network=simnet unlock
```

### Generate a new block
In the simnet network the news blocks must to be mine manually. Run this cmd (every 10 minutes) to keep the lnd node synchronised with the btcd node    
```bash
# Docker compose
docker exec -it lightning-playground-btcd-1 btcctl --simnet generate 1
# Kubernetes
kubectl exec -it btcd-0 -n lightning-playground -- btcctl --simnet generate 1
```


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
 1. Connect a peer with the URI of another node: "Connect peer" button next to the channel list.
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
     A closing channel only completes once blocks are mined, as above.
  6. Check the balance of a node in the "Balance" section: on-chain confirmed, unconfirmed and total, then the channel balances (local, remote, pending open, in-flight HTLCs). Each amount in sat also shows an approximate BTC value (2 decimals).
     The balance is refreshed when a node is selected, after a channel is opened or closed, or with the ↻ button. The wallet must be unlocked.

### Adding lnd node (increase de replicas number)
```bash
kubectl scale statefulset lnd --replicas=5
```

---------------------------------------------------------------------------------------------

## Note :
The app works with a LND customised [LMare/lnd](https://github.com/LMare/lnd/tree/feature/gRPC-alias-color).
This version allow to modify the alias and the color of the node LND by gRPC call.

-------------------------------------------------------------------------------------------
## Working in progress

Rapport pas à pas du pipeline ELT (où il en est, blocages et commandes de déploiement, exercices) : [docs-schema/ELT_PIPELINE.md](docs-schema/ELT_PIPELINE.md)

StatefulSet: duckdb
  - [] container: duckdb-sql-server : execute and return des SQL request on the warehouse.duckdb
  - [X] container: duckdb-elt-service : mini server for the 
      * [X] load with incremental merge
      * [X] dbt
        - [] dbt scripts 
  - [X] volume: warehouse.duckdb

StatefulSet: [X] minio (helm)

StatefulSet: [X] postges (helm)

Deployment: prefect-worker
  - [X] prefect-server : orchestrate flow 
  - [X] prefect-worker : client that call the server in loop and then create ephemeral pod to execute the flow
  - [] flow
       - [X] export posgres to minio : format parquet
       - [X] trigger duckdb-elt-service : load
       - [X] trigger duckdb-elt-service : dbt
  - [X] load the flow in the server : `make deploy-flows`, then `make run-flow`

Deployment: [] Dashboard backend  : go app that call duckdb-sql-server to return analytics data
Deployment: [] Dashboard frontend : with React

Deployment: api (lightning)
  - [] trace event in posgres to have data for the process   


---------------------------------------------------------------------------------------------
## TODO 
  - Warehouse + ELT : Stack identified : DuckDB + dbt + Perfect (Airflow in a second time ?)
  - archi hexagonal to complete TI for test cover
  - monitoring (alerts)
  - monitoring (logs)
  - Wallet creation (`InitWallet`, still done with lncli) to be handled by the api via gRPC `WalletUnlocker` service.
  - Define NetworkPolicies to restrict communication paths (ingress ↔ api ↔ LND ↔ btcd) ?
  - infra as code (Terraform + kubernetes with Kind) ?
  - LLM

