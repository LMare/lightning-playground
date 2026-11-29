
**Exécuter localement**
`go run ./api/cmd` (l'interface est servie par l'api : http://localhost:8080, sondes/métriques sur :9090)



**Generate gRPC clients**
1. installation de protoc : https://protobuf.dev/installation/
2. installation des plugins go pour protoc
    go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
    go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
3. télécharger les fichiers *.proto, tous depuis le même tag que l'image LND utilisée (`LND_TAG` dans `.env`) : https://github.com/lightningnetwork/lnd/tree/v0.21.8-beta/lnrpc
   (`lightning.proto`, `stateservice.proto`, `walletunlocker.proto`, `routerrpc/router.proto`, `peersrpc/peers.proto`) et les placer dans `api/gRPC/`
4. générer les clients go, depuis `api/gRPC/` :
   ```bash
   protoc --go_out=. --go-grpc_out=. lightning.proto stateservice.proto walletunlocker.proto
   L=github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc
   protoc --go_out=. --go-grpc_out=. --go_opt=Mlightning.proto=$L --go-grpc_opt=Mlightning.proto=$L router.proto peers.proto
   ```


**Inclure external lib :**
`go get github.com/joho/godotenv`


**Get docker image  from btcsuite/btcd (no official image in dockerHub) :**
`git clone --depth 1 https://github.com/btcsuite/btcd.git`
`docker build -t btcsuite/btcd:latest .`


**start container docker**
`docker-compose up -d`

**connexion in the container**
`docker exec -it lnd1 bash`

**init the wallet ln to generate macaroons then unlock it**
`lncli --network=simnet create`
`lncli --network=simnet unlock`

**Copy macaroons + certificate from the lnd container :**
**Certificat TLS**
`docker cp lnd1:/root/.lnd/tls.cert .`
**Macaroons**
`docker cp lnd1:/root/.lnd/data/chain/bitcoin/simnet/admin.macaroon .`
`docker cp lnd1:/root/.lnd/data/chain/bitcoin/simnet/invoice.macaroon .`
`docker cp lnd1:/root/.lnd/data/chain/bitcoin/simnet/readonly.macaroon .`

**Activate taproot by gererating some blocks in simnet (note : new coinbase need a maturity of 100 to be avairiable)**
`docker exec -it btcd btcctl --simnet generate 1500`


**purge docker**
`docker image prune -f && docker builder prune`

**purger go**
`go clean -cache -testcache -modcache`


**Run TU**
`go test ./api/... -v`
# cover of TU + rapport
`go test -coverprofile=cover.out ./api/internal/infra/http/lightning/`
`go tool cover -html=cover.out`


**start/stop cluster**
```bash
docker start lightning-playground-control-plane
docker stop lightning-playground-control-plane
```
=> semble poser des soucis d'IP en redémarrant... à tester :
`kubectl delete deployment api -n lightning-playground`

**Migration depuis l'ancien frontend (une seule fois)** : le service `frontend` a été supprimé, `kubectl apply -R` ne supprime pas les ressources retirées :
`kubectl delete deploy/frontend svc/frontend ingress/frontend-ingress -n lightning-playground`

**NATS : voir les notifications qui circulent entre les pods API**
`kubectl run -it --rm natscli --image=natsio/nats-box -- nats sub 'lp.>' -s nats://nats:4222`

**images dans kind**
`docker exec -it lightning-playground-control-plane crictl images | grep LMare`
pour supprimer
`docker exec -it lightning-playground-control-plane crictl rmi <IMAGE_ID>`
