# Architecture de l'API (hexagonale)

L'API Go (`api/internal/`) suit une architecture hexagonale (ports & adapters) :
le métier ne connaît ni HTTP, ni gRPC, ni PostgreSQL ; ce sont les adaptateurs de `infra/` qui s'adaptent au métier.

```mermaid
graph LR
    subgraph IN["infra/http (adaptateurs entrants)"]
        HL["lightning handlers<br/>+ DTO + templates"]
        HA["auth<br/>session · CSRF · comptes"]
        HW["web<br/>layout · menu · pages · assets"]
        HC["common<br/>probes · version · SSE handler"]
    end

    subgraph BIZ["business (aucune dépendance vers infra)"]
        subgraph LN["lightning"]
            LAPP["application<br/>NodeService · ChannelService"]
            LDOM["domain<br/>NodeID · Viewer · NodeInfo · PeerAddress · PaymentUpdate"]
            LPORT["port<br/>NodeInspector · WalletGateway<br/>ChannelGateway<br/>PaymentGateway · PaymentNotifier<br/>NodeRepository"]
        end
        subgraph AC["account"]
            AAPP["application<br/>SetupService · AuthService<br/>AccountService"]
            APORT["port<br/>Account/Session/SetupRepository<br/>PasswordHasher · Clock · NodeCatalog"]
        end
    end

    subgraph OUT["infra (adaptateurs sortants)"]
        GRPC["grpc/lnd<br/>Gateway"]
        FS["filesystem<br/>node repository"]
        SSE["sse<br/>hub + PaymentNotifier + Bus"]
        NATSB["nats<br/>Bus (core NATS)"]
        PG["postgres<br/>comptes · sessions · setup"]
        CR["crypto<br/>bcrypt"]
    end

    HL --> LAPP
    HA --> AAPP
    LAPP --> LPORT
    AAPP --> APORT
    LPORT -. implémenté par .-> GRPC
    LPORT -. implémenté par .-> FS
    LPORT -. implémenté par .-> SSE
    APORT -. implémenté par .-> PG
    APORT -. implémenté par .-> CR
    APORT -. implémenté par .-> FS
    GRPC -->|gRPC + macaroon| LND["LND nodes"]
    PG --> DB[("PostgreSQL")]
    SSE --> NATSB
    NATSB -->|pub/sub, si NATS_URL| NATSSRV[("NATS")]
    HC --> SSE
    BOOT["bootstrap<br/>(composition root)"] -.-> IN
    BOOT -.-> OUT
```

## Règle de dépendance
`business/` n'importe **jamais** `infra/`, `bootstrap/`, `testsupport/`, les types protobuf LND (`api/gRPC`) ni la config racine,
et les deux contextes (`lightning`, `account`) ne s'importent pas entre eux.
Cette règle est vérifiée automatiquement par `api/internal/archtest/architecture_test.go`.

Côté HTTP, les pages de navigation (accessibles depuis le menu) sont toutes dans `infra/http/web`. Les paquets `infra/http/lightning` et `infra/http/auth` ne contiennent que des ressources (fragments HTMX et JSON, authentification) et n'importent pas `web` (ce n'est plus vérifié par un test automatique) ; `auth` rend les pages publiques à travers son interface `Pages`, implémentée par `web`.

## Arborescence
```
api/
  cmd/                      point d'entrée (main.go + migrations au démarrage)
  gRPC/                     .proto LND + stubs générés (ne pas éditer à la main)
  internal/
    business/
      lightning/            domain/  port/  application/
      account/              domain/  port/  application/
    infra/
      http/common/          helpers (réponses JSON/HTMX, Fail), probes, version, handler SSE, cookie de session (`lp_sid`), identifiant d'onglet (`X-Tab-ID`)
      http/web/             toutes les pages : render.go (Page, ActivePage, RenderPage), pages.go (/, /hello, /node, /node/panel, /account, /admin/users, /setup/node), public.go (login et setup, sans htmx), static.go (assets sous /asset/), templates/
      http/lightning/       ressources uniquement : handlers, DTO, templates HTMX embarqués (balance, channels, nodes, nodeInfo, uri, paymentRequest)
      http/auth/            middleware RequireAuth et CSRF, cookie `lp_auth`, handlers setup, login, logout, mot de passe et comptes, template accounts.gohtml
      grpc/lnd/             Gateway (client LND), fabrique de clients gRPC, résolution des connexions
      postgres/             connexion + repositories des comptes, sessions et setup
      crypto/               hachage bcrypt des mots de passe
      filesystem/           repository des nœuds (dossiers sous NODE_STORAGE)
      sse/                  hub SSE, interface Bus + LocalBus, PaymentNotifier
      nats/                 Bus sur NATS (core) : publication et abonnement `lp.notify.>`
    bootstrap/              composition root (câblage manuel) + deux routeurs (app, ops)
    shared/exception/       AppError (file:line + chaîne de causes)
    testsupport/            mocks + TestHarness
    integration/            tests d'intégration via le vrai routeur
    archtest/               test de la règle de dépendance
```

## Contexte `lightning`

| Couche | Contenu |
|--------|---------|
| `domain` | `NodeID` (validé : lettres, chiffres, `_`, `-`), `NodeSummary` (avec `WalletState`), `NodeInfo`, `PeerAddress` (`pubkey@host`), `Channel` (canal ouvert ou en attente : `Point`, `RemotePubKey`, `CapacitySat`, `LocalBalanceSat`, `RemoteBalanceSat`, `Status`, méthode `IsClosable`), `ChannelPoint` (`txid:index`, parsé par `ParseChannelPoint` : txid de 64 hex en minuscules, index `uint32`), `ChannelStatus` (`active`, `inactive`, `pending_open`, `closing`, `force_closing`), `NetworkGraph` et `ChannelGraph` (graphe vu par un nœud, puis fusionné par `BuildChannelGraph` pour les nœuds lisibles par le compte), `PaymentUpdate`, `WalletState` (`IsReady` : `rpc_active` et `server_active`), `Balance` (`OnChainBalance` confirmé/non confirmé/verrouillé/réserve anchor, `ChannelBalance` local/distant/pending-open/unsettled ; `TotalSat` calculé dans le domaine), erreurs métier (`ErrWalletNotReady`, `ErrInvalidNodeID`, `ErrInvalidPeerAddress`, `ErrInvalidAmount`, `ErrInvalidChannelPoint`, `ErrChannelNotFound`, `ErrChannelNotClosable`, `ErrChannelPeerOffline`, `ErrNoRecoverySeed`, `ErrWalletMustBeRestored`), `BootstrapWallet` (nœud d'amorçage et sa seed configurée), `MiningRewardsMissing` |
| `port` (sortants) | `NodeRepository`, `NodeInspector` (`GetSummary`, `GetWalletState`, `GetInfo`, `UpdateAppearance`), `WalletGateway` (`Unlock`, `Create`, `Restore`, `SubscribeState`, `GetBalance`), `ChannelGateway` (`AddPeer`, `OpenChannel`, `ListChannels`, `CloseChannel`), `GraphGateway` (`DescribeGraph`), `PaymentGateway`, `PaymentProgress`, `PaymentNotifier`, `NodeNotifier` (`StateChanged`, `Ready`, `NotReady`), `NodeAccessRevoker` |
| `application` | `NodeService` (lister, infos, URI, alias/couleur, déverrouillage, création et restauration du wallet, état du nœud d'amorçage, disponibilité du nœud, suivi de l'état après unlock/création, solde), `ChannelService` (peer, ouverture, liste et fermeture de canaux, facture, paiement), `GraphService` (`ChannelGraph` : lit chaque nœud accessible au `Viewer`, un nœud illisible est listé sans faire échouer la requête), `NodeAccessService` (révocation) |
| adaptateurs | `grpc/lnd.Gateway` implémente `NodeInspector` + `WalletGateway` + `ChannelGateway` + `GraphGateway` + `PaymentGateway` + `NodeAccessRevoker` (`postgres` lui fournit le `MacaroonStore`) ; `filesystem` → `NodeRepository` ; `sse.PaymentNotifier` → `PaymentNotifier` ; `sse.NodeNotifier` → `NodeNotifier` ; `http/lightning` appelle les services |

Les erreurs de validation du métier sont des sentinelles (`errors.Is`) : le handler répond **400** pour elles et **500** pour les autres.

## Contexte `account`

| Couche | Contenu |
|--------|---------|
| `domain` | `Account` (`Role` `admin`/`user`, `NodeID` brut, `""` = aucun), `Username` (`^[a-z0-9_-]{3,32}$`, en minuscules), `ValidateNewPassword` (8 à 72 octets, jamais tronqué), `Session` (7 jours, 12 h d'inactivité), `SetupCode` (24 h), `Principal`, erreurs métier |
| `port` | `AccountRepository`, `SessionRepository`, `SetupRepository`, `PasswordHasher`, `Clock`, `NodeCatalog` (satisfait par le repository des nœuds, sans importer `lightning`) |
| `application` | `SetupService` (code d'installation, création de l'admin), `AuthService` (connexion, session, déconnexion, mot de passe), `AccountService` (admin : lister, créer un utilisateur, attribuer un nœud ; le nœud de l'admin ne change jamais) |

## Authentification et autorisation

- Chaîne du routeur app : `WithSession(CSRF(RequireAuth(withActor(router))))`. Tout est protégé par défaut ; seuls `/login`, `/setup` et `/asset/` sont publics (`router.addPublic`). Le routeur ops n'a rien de tout cela.
- Session : jeton aléatoire de 32 octets dans le cookie `lp_auth` (`HttpOnly`, `SameSite=Lax`, `Path=/`, sans `Max-Age`) ; Postgres ne garde que son SHA-256. `Secure` suit `COOKIE_SECURE` (`auto` : TLS ou `X-Forwarded-Proto: https` ; `true` ; `false`, valeur de compose). Le compte est relu à chaque requête, donc un changement de nœud s'applique tout de suite.
- Sans session : page → 303 `/login` ; htmx → 401 avec `HX-Redirect: /login` ; API → 401 JSON.
- CSRF : POST, PUT, PATCH et DELETE refusés (403) si `Origin` ne correspond pas à l'hôte ou si `Sec-Fetch-Site: cross-site`.
- Autorisation : `/admin/users`, `/setup/node`, `/api/v1/setup/node/wallet` et `/api/v1/accounts*` sont réservés à l'admin (403). Les routes d'un nœud passent par `nodeIDFromRequest` (ou `HandleNodePanel`), qui vérifie `Viewer.CanAccess` (403) ; la liste des nœuds ne contient et n'interroge que ceux du `Viewer`.
- Premier lancement : tant qu'aucun admin n'existe, chaque instance écrit au démarrage son code dans le log (`SETUP REQUIRED: ...`) et tout mène à `/setup` (303, `HX-Redirect`, ou 503 JSON `setup required`). Le code est lu sans tenir compte de la casse, des espaces et des tirets. La création de l'admin est atomique (ligne unique `setup_state`) : une seule instance gagne, l'autre répond 409. L'admin reçoit le nœud `BOOTSTRAP_NODE` (défaut `lnd-0`). Ensuite `/setup` répond 404.
- Connexion, setup et déconnexion changent le cookie `lp_sid`. Les échecs de connexion sont journalisés (identifiant et adresse, jamais le mot de passe). Il n'y a pas de limitation de débit.
- Flux SSE : `auth.Handler.EndWithSession` relit la session toutes les `SSE_SESSION_CHECK_INTERVAL` (défaut `10s`) et termine le flux dès qu'elle est révoquée ou expirée, ou si elle ne peut pas être vérifiée. La lecture (`AuthService.CheckSession`) interroge le dépôt partagé, donc une révocation faite par l'autre instance est vue, et n'écrit rien : un flux ouvert ne prolonge pas la session.
- Changement de mot de passe : les sessions sont fermées avant l'écriture du nouveau mot de passe, puis à nouveau après.
- Les requêtes vers LND de l'admin, et le travail sans acteur (système), utilisent `admin.macaroon` ; celles d'un utilisateur utilisent son macaroon réduit (voir « Macaroons des utilisateurs »).

### Tableau des autorisations

| Accès | Routes | Contrôle |
|-------|--------|----------|
| public | `/login` (GET, POST), `/setup` (GET, POST ; 404 une fois l'admin créé), `/forgot` (GET, POST ; jamais redirigé vers `/setup`), `/set-password` (GET, POST ; jamais redirigé vers `/setup`), `/asset/...` | aucune session |
| tout compte connecté | `/`, `/hello`, `/node`, `/node/panel`, `/graph`, `/account`, `/api/v1/auth/logout`, `/api/v1/auth/password`, `/api/v1/auth/email`, `/api/v1/lightning/nodes` (liste filtrée), `/api/v1/lightning/graph` (graphe filtré, voir ci-dessous), `/api/v1/lightning/peer-labels` (GET), `/api/v1/stream-event`, `/api/v1/version` | session (`RequireAuth`) |
| un nœud (`id`) | `/api/v1/lightning/{nodeInfo,uri,peer,channel,channels,channel/close,balance,invoice,payment,alias,wallet/unlock,wallet/create}` | `nodeIDFromRequest` → `Viewer.CanAccess` (403) ; l'acteur est l'admin, ou l'utilisateur qui possède ce nœud |
| admin | `/admin/users`, `/setup/node`, `/api/v1/setup/node/wallet`, `/api/v1/accounts` (GET, POST), `/api/v1/accounts/node` (PUT), `/api/v1/accounts/nodes` (GET, POST), `/api/v1/lightning/peer-labels` (PUT, DELETE) | `AdminOnly` (403) |
| ops (port 9090) | `/health`, `/ready`, `/metrics` | aucun (réseau du cluster) |

Les écritures (POST, PUT, PATCH, DELETE) passent aussi par le contrôle CSRF, avant l'authentification.

Graphe des canaux (`/graph`, `/api/v1/lightning/graph`) : ce que voit un compte dépend de ce qu'il peut lire. Le service ne lit que les nœuds accessibles au `Viewer` (admin : tous ; utilisateur : son nœud, avec son macaroon réduit), donc aucun appel gRPC vers un autre nœud n'est fait.
- Admin : tous les nœuds, et les soldes de tous les canaux.
- Utilisateur : le graphe public tel que son nœud le connaît (nœuds, capacités, états : ce sont des données de gossip que son macaroon `info:read` lit déjà), les libellés des pairs, et les soldes des seuls canaux de son nœud. Les soldes des autres canaux restent cachés, comme dans Lightning. L'identifiant playground (`lnd-N`) n'est donné que pour son nœud.
- Compte sans nœud : graphe vide, message « No node assigned », sans appel gRPC.
- Nœud illisible (verrouillé, injoignable) : listé dans `unreadNodes` ; les autres nœuds sont dessinés et la réponse reste 200.
- Le graphe d'un utilisateur peut être en retard sur celui de l'admin, le temps que son nœud reçoive les annonces de canaux.

## Exemple de flux : connexion puis accès à un nœud
```
POST /login                                    (username, password dans le corps)
  → auth.Handler.HandleLogin → AuthService.Login
      compte inconnu ou mot de passe faux → 401 "Invalid username or password." (journalisé sans le mot de passe)
  ← 303 / ; jeton de session dans le cookie lp_auth ; RotateSession (nouveau lp_sid)

GET /api/v1/lightning/balance?id=lnd-1         (cookie lp_auth)
  → RequireAuth : AuthService.Authenticate (session valide, compte relu depuis Postgres)
  → withActor : UserActor(compte, nœud du compte)
  → lightning.HandleGetBalance → nodeIDFromRequest : Viewer.CanAccess(lnd-1) faux → 403
  → NodeService.GetBalance → grpc/lnd.Gateway.open : acteur utilisateur, nœud possédé → macaroon réduit
      (MacaroonStore.Reserve, bake avec l'admin si absent) ; jamais admin.macaroon
```

## Macaroons des utilisateurs

L'api est le seul client de LND : un utilisateur ne voit et ne télécharge jamais de macaroon. Le macaroon réduit protège contre une erreur d'autorisation de l'api (le nœud d'un autre refuse ce macaroon, et les RPC hors permissions sont refusées), pas contre une api compromise.

- Acteur : dans `RequireAuth`, `bootstrap.withActor` met dans le contexte `domain.AdminActor()` ou `domain.UserActor(compte, nœud)`. Un contexte détaché (`context.WithoutCancel`, le suivi) le garde. Les routes publiques n'ont pas d'acteur : elles ne doivent joindre aucun nœud.
- `grpc/lnd.Gateway.open` : pour un utilisateur, autre nœud ou aucun nœud → `ErrNodeForbidden` sans connexion ; sinon lecture du credential (`MacaroonStore.Reserve`), et s'il n'a pas encore de macaroon, `BakeMacaroon` avec la connexion admin puis enregistrement. La connexion porte ces octets (`NodeConnection.Macaroon`). Un échec du bake donne `ErrWalletNotReady` (400 sur `/balance`, erreur générique ailleurs) ; il n'y a **jamais** de repli sur `admin.macaroon`. `State` et `WalletUnlocker` restent sans macaroon.
- Permissions (`grpc/lnd/user_macaroon.go`, seule liste à relire) : `read` et `write` sur `info` (`read` seul), `onchain`, `offchain`, `invoices`, `peers`, `address`. Rien sur `macaroon`, `signer` ni `uri`.
- Stockage : table `node_credentials` (migration `0006`), un credential par compte, avec un `root_key_id` (séquence à partir de 1000, jamais réutilisé). Les 2 instances peuvent faire le bake en même temps, sous le même `root_key_id`. Un credential n'est créé, ou remplacé quand il vise un autre nœud, que tant que le compte possède le nœud (le compte est verrouillé le temps de la requête SQL) : une requête partie avant un changement de nœud ne peut rien recréer. Après le bake, le credential est relu : s'il a disparu entre-temps, la clé racine est de nouveau supprimée.
- Révocation : après `PUT /api/v1/accounts/node`, `NodeAccessService.Revoke` supprime la ligne puis appelle `DeleteMacaroonID` sur l'ancien nœud. Un nœud injoignable est seulement journalisé (le macaroon n'a jamais quitté l'api). Si la ligne ne peut pas être supprimée, l'erreur est journalisée et l'attribution reste enregistrée.

## Premier lancement : le nœud d'amorçage

btcd lit son adresse de minage au démarrage. C'est la première adresse `np2wkh` d'une seed aezeed **publique, réservée à simnet**, fournie à l'api par `BOOTSTRAP_WALLET_SEED` (`.env` et compose ; Secret `api-bootstrap` sur Kubernetes). Les récompenses appartiennent donc au wallet de `BOOTSTRAP_NODE` dès qu'il est restauré depuis cette seed.

- `/setup/node` affiche l'état du nœud : sans wallet, un formulaire de mot de passe (restauration) ; verrouillé, le déverrouillage ; utilisable, le solde on-chain confirmé et le lien vers `/node` (avertissement si le solde est nul au-delà de 100 blocs). La section se recharge sur `node-state-changed`.
- `NodeService.RestoreBootstrapWallet` : `ValidateNewWalletPassword`, seed utilisable, état `non_existing`, puis `WalletGateway.Restore` (`InitWallet` avec la seed et `recovery_window` 100), puis le suivi, borné ici à 30 min car le nœud n'est utilisable qu'après le parcours de la chaîne (environ 30 s pour 1500 blocs).
- Tant qu'une seed est configurée, même mal formée, aucun wallet aléatoire n'est créé sur ce nœud : `/api/v1/lightning/wallet/create` le refuse, et la liste et le panneau ne le proposent pas. Une seed mal formée est journalisée au démarrage (sans ses mots) et rien n'est restauré.
- Sans seed, `/setup/node` propose la création normale et prévient que les récompenses de minage n'arriveront pas sur ce nœud.

## Routes HTTP
L'API est le seul serveur web de l'application : il sert les pages, les assets statiques, les fragments HTMX et le JSON. Il n'y a plus de service frontend.
Les handlers répondent en HTML (fragments HTMX) si l'en-tête `HX-Request: true` est présent, sinon en JSON (réponses avec `Vary: HX-Request`). Les pages (`/`, `/hello`, `/node`, `/account`, `/admin/users`, `/setup/node`, `/login`, `/setup`) et `/node/panel` sont HTML uniquement.

Règle de préfixe : une route est une « API » si elle expose des données ou une action, quel que soit le format de la réponse (JSON ou fragment HTMX). Toutes les routes API sont enregistrées sous `/api/v1` (`router.addAPI` dans `bootstrap/router.go`, `apiPrefix = "/api/v1"`), et leur label de métrique porte le même préfixe. Les pages, `/node/panel`, `/asset/` et les routes ops gardent leur chemin.

### Ports
| Port | Variable | Contenu | Exposition |
|------|----------|---------|------------|
| app `8080` | `API_PORT` | pages, `/asset/`, `/node/panel`, API sous `/api/v1` (`/api/v1/lightning/*`, `/api/v1/auth/*`, `/api/v1/accounts*`, `/api/v1/setup/node/wallet`, `/api/v1/stream-event`, `/api/v1/version`) | compose : `3000:8080` ; ingress `app-ingress` (service `api`, port `api`) |
| ops `9090` | `API_OPS_PORT` | `/health`, `/ready`, `/metrics` | interne au cluster uniquement (probes, ServiceMonitor, port `ops`) ; non publié par compose ni par l'ingress. `/ready` dépend de NATS (voir « Notifications SSE ») |

Les deux listeners sont ouverts (`net.Listen`) avant le `Serve` de l'un ou l'autre, pour que `/ready` ne réponde pas avant que l'app écoute. Les deux routeurs partagent un registre Prometheus ; seul le routeur app compte les requêtes (`http_requests_total`), donc les sondes et les scrapes ne sont pas comptés. Sur le port app, `/health`, `/ready` et `/metrics` renvoient 404.

### Routes
| Route | Méthode | Cas d'usage |
|-------|---------|-------------|
| `/`, `/hello` | GET | page d'accueil (`web.HandleHome`, HTML uniquement) |
| `/node` | GET | page des nœuds (`web.HandleNodePage`, HTML uniquement, liste chargée par `hx-get="/api/v1/lightning/nodes"`) |
| `/node/panel?id=` | GET | fragment HTML du panneau d'un nœud (`web.HandleNodePanel`, HTML uniquement) ; une seule lecture d'état (`NodeService.GetAvailability`) ; si le nœud est `usable`, le panneau complet dont les sections se chargent ensuite, sinon un panneau bloqué (voir « Exemple de flux : déverrouillage du wallet ») ; `HX-Trigger-After-Swap: node-selected` (après le swap, pas avant : la liste des nœuds relit `#selected-node` et doit voir le nouveau panneau ; avec `HX-Trigger`, la sélection n'apparaissait qu'au clic suivant) ; id invalide → toast d'erreur, sans en-tête |
| `/login` | GET, POST | publique ; connexion (`username`, `password` dans le corps) ; succès → 303 `/`, échec → 401 |
| `/setup` | GET, POST | publique tant qu'aucun admin n'existe, 404 ensuite (`code`, `username`, `password`, `confirm`) ; succès → 303 `/setup/node` |
| `/setup/node` | GET | admin ; état du nœud `BOOTSTRAP_NODE` uniquement (voir « Premier lancement : le nœud d'amorçage ») |
| `/api/v1/setup/node/wallet` | POST | admin ; restaure le wallet de `BOOTSTRAP_NODE` depuis la seed configurée (`password`, `confirm` dans le corps uniquement ; tout `id` est ignoré) ; HTMX : `HX-Trigger: wallet-created` et un toast ; sinon 204 ; la seed n'est jamais renvoyée ; `Cache-Control: no-store` |
| `/graph` | GET | page du graphe des canaux (`web.HandleGraphPage`, HTML uniquement) ; le graphe est chargé par `hx-get="/api/v1/lightning/graph"` (au chargement, toutes les 30 s, sur `node-state-changed` et sur le bouton ↻) |
| `/account` | GET | changement de son mot de passe |
| `/admin/users` | GET | admin ; page des comptes (liste chargée par `hx-get="/api/v1/accounts"`) |
| `/api/v1/auth/logout` | POST | fin de la session ; htmx : `HX-Redirect: /login`, sinon 303 |
| `/api/v1/auth/password` | POST | `currentPassword`, `password`, `confirm` ; ferme les autres sessions du compte |
| `/api/v1/auth/email` | POST | `currentPassword`, `email` (corps uniquement) ; agit sur le compte connecté ; `email` vide = le supprime ; mauvais mot de passe 400, adresse invalide 400, déjà prise 409 (htmx : toast) ; les sessions restent |
| `/forgot` | GET, POST | publique ; formulaire `email` ; le POST répond toujours 200 avec la même page et le même texte (adresse inconnue, mal formée, sans mailer, échec d'envoi) ; si l'adresse est connue, mail d'un lien `APP_BASE_URL/set-password?token=` (1 h, usage unique, révoque le lien précédent) ; rien n'est journalisé de l'adresse ni du lien ; la page `/login` y renvoie |
| `/api/v1/accounts` | GET, POST | admin ; liste (JSON sans hash, ou fragment avec les formulaires) ; création (`username`, `email`, `password`, `confirm`, `nodeId`) ; sans mot de passe mais avec `email`, c'est une invitation : mot de passe inutilisable et mail d'un lien `APP_BASE_URL/set-password?token=` (72 h, usage unique) ; email invalide 400, déjà pris 409, mail désactivé (`SMTP_ADDR` vide) 501 sans création, échec d'envoi : le compte reste (500, renvoi possible) ; `HX-Trigger: accounts-changed` |
| `/api/v1/accounts/invitation` | POST | admin ; renvoie l'invitation (`accountId`) : le lien précédent est révoqué ; 404 compte inconnu, 409 sans email, 501 mail désactivé |
| `/set-password` | GET, POST | publique ; GET `?token=` : formulaire (token en champ caché) ou page 400 « lien invalide ou expiré » ; POST (`token`, `password`, `confirm`, lus dans le corps) : le mot de passe est validé avant de consommer le lien, succès → 303 `/login` sans session, termine toutes les sessions du compte ; `Cache-Control: no-store`, `Referrer-Policy: no-referrer` |
| `/api/v1/accounts/node` | PUT | admin ; `accountId`, `nodeId` (vide = retirer), `HX-Trigger: accounts-changed` |
| `/api/v1/accounts/nodes` | GET, POST | admin ; GET : JSON `{count, max, free, starting, provisioning}` ; en htmx, c'est le poll de la page (`?starting=lnd-4`, 204, `HX-Trigger: accounts-changed` quand l'ensemble des nœuds en démarrage change). POST : ajoute un nœud (Kubernetes : scale du StatefulSet `lnd` +1) ; 202 `{nodeId, state: starting}` ; 409 (nœud en démarrage, conflit avec une autre instance, limite `MAX_LND_NODES`) ; 501 (nœuds fixes, docker compose) |
| `/asset/...` | GET | assets statiques embarqués (JS, CSS, images) ; pas de listing de répertoire |
| `/api/v1/lightning/nodes` | GET | liste des nœuds accessibles au compte (tous pour l'admin) avec l'état de leur wallet (`walletState`, libellé `walletLabel`) ; `?selected=` (HTMX) marque la ligne sélectionnée (`aria-current`) |
| `/api/v1/lightning/nodeInfo?id=` | GET | état d'un nœud |
| `/api/v1/lightning/uri?id=` | GET | première URI publique du nœud |
| `/api/v1/lightning/wallet/unlock` | POST | déverrouiller le wallet (`id`, `password` dans le corps uniquement) ; `HX-Trigger: wallet-unlocked` si succès |
| `/api/v1/lightning/wallet/create` | POST | créer le wallet d'un nœud `non_existing` (`id`, `password`, `confirm` dans le corps uniquement) ; HTMX : `HX-Trigger: wallet-created` et le fragment de la seed (24 mots, affichée une fois) ; JSON : `{"mnemonic":[…]}` ; `Cache-Control: no-store` ; refusé (400) sur `BOOTSTRAP_NODE` quand une seed est configurée |
| `/api/v1/lightning/peer` | POST | connecter un peer (`id`, `uri`) ; HTMX : `HX-Trigger: peer-added` si succès (pas sur erreur, pas hors HTMX) |
| `/api/v1/lightning/channel` | POST | ouvrir un canal (`id`, `pubKey`, `amount`) ; HTMX : `HX-Trigger: channel-opened` si succès (pas sur erreur, pas hors HTMX) |
| `/api/v1/lightning/balance` | GET | solde on-chain et canaux (`id`) ; JSON ou HTMX (`balance.gohtml`) ; 400 "The wallet is not unlocked." si le wallet n'est pas prêt |
| `/api/v1/lightning/peer-labels` | GET / PUT / DELETE | noms donnés aux pairs (table `peer_labels`, port `PeerLabelRepository`, indépendants des nœuds : pas d'`id`, aucun appel gRPC). GET : tout compte connecté ; JSON `[{pubKey,label}]` ou HTMX (`<option>` du `<datalist id="peer-options">`). PUT (`pubKey` 66 hex, `label` 1 à 64 caractères) et DELETE (`pubKey`, lu dans le corps urlencoded) : admin seulement (403 sinon) ; HTMX : `HX-Trigger: peer-labels-changed`. La liste des canaux expose `peerLabel` (`""` sans nom) ; une lecture en échec des noms n'empêche pas la liste des canaux |
| `/api/v1/lightning/channels` | GET | lister les canaux ouverts et en attente (`id`) ; JSON ou HTMX (`channels.gohtml`) |
| `/api/v1/lightning/graph` | GET | graphe des canaux des nœuds accessibles au compte (pas d'`id` : le `Viewer` décide) ; HTMX : fragment SVG + tableau (`channelGraph.gohtml`) ; JSON sinon : `nodes` (`pubKey`, `alias`, `color`, `label`, `nodeId` seulement pour les nœuds lus, `self`), `channels` (`channelPoint`, `node1`, `node2`, `capacitySat`, `status`, `balance1Sat`/`balance2Sat` seulement si connus), `unreadNodes` |
| `/api/v1/lightning/channel/close` | POST | fermer un canal (`id`, `channelPoint` `txid:index`, `force` optionnel, défaut `false`) ; `HX-Trigger: channel-closed` si succès. Pré-contrôle applicatif : canal inconnu, non fermable ou pair hors ligne (fermeture coopérative) -> 400 |
| `/api/v1/lightning/invoice` | POST | créer une facture (`id`, `memo`, `amount`) |
| `/api/v1/lightning/payment` | POST | payer une facture (`id`, `paymentRequest`), progression via SSE vers l'onglet qui paie (`X-Tab-ID`), ou vers sa session à défaut |
| `/api/v1/lightning/alias` | PUT | changer alias et couleur (`id`, `alias`, `color`) : un seul appel `peersrpc.Peers/UpdateNodeAnnouncement` ; renvoyer les valeurs actuelles est un succès ; `HX-Trigger: alias-updated` si succès |
| `/api/v1/stream-event?tab=` | GET | flux SSE de la session (cookie `lp_sid`) et de l'onglet (`tab`) ; événements `init`, `message`, `error`, `node-state` (voir « Notifications SSE ») |
| `/api/v1/version` | GET | version (port app) |
| `/health`, `/ready`, `/metrics` | GET | sondes et métriques Prometheus (port ops `9090` uniquement) |

## Exemple de flux : liste des nœuds
```
GET /api/v1/lightning/nodes
  → http/lightning.HandleListOfNodes        (JSON, ou fragment HTMX si HX-Request)
  → application.NodeService.ListNodes       ids lus par le NodeRepository (filesystem)
  → grpc/lnd.Gateway.GetWalletState         lnrpc.State/GetState (pas besoin de GetInfo)
      erreur (dial, macaroon, RPC)          → state "unreachable", le nœud est tout de même listé
  → grpc/lnd.Gateway.GetSummary             GetInfo (alias, couleur), seulement si rpc_active ou server_active
      erreur                                → nœud gardé, sans alias ni couleur
  ← walletState (valeur brute) + walletLabel (Unlocked / Starting / Locked / No wallet / Unreachable / Unknown)
```
`lnrpc.State/GetState` et `lnrpc.WalletUnlocker` (unlock, create) sont joignables sans macaroon : la connexion est ouverte avec un `MacaroonPath` vide pour ces services (`grpc/lnd.Gateway.openUnauthenticated`), donc un nœud sans wallet est bien vu `non_existing` (« No wallet »), pas `Unreachable`.

## Exemple de flux : déverrouillage du wallet
```
POST /api/v1/lightning/wallet/unlock          (id et password dans le corps uniquement, jamais dans la query string)
  → http/lightning.HandleUnlockWallet       lit le password avec PostFormValue, valide l'id
  → application.NodeService.UnlockWallet    password vide → ErrWalletPasswordRequired (400)
      → NodeInspector.GetWalletState        lnrpc.State/GetState ; erreur (nœud injoignable) → 500, pas d'appel à Unlock
      → état non_existing → ErrWalletNotCreated (400) ; état autre que locked → ErrWalletNotLocked (400)
  → port WalletGateway.Unlock               ← grpc/lnd.Gateway : lnrpc.WalletUnlocker/UnlockWallet (synchrone)
      message LND "invalid passphrase"           → ErrInvalidWalletPassword (400)
      "already unlocked" / "wallet not found"    → ErrWalletNotLocked / ErrWalletNotCreated (400)
      autre erreur                               → 500
  ← succès : HX-Trigger: wallet-unlocked (aussi hors HTMX) + toast de succès
    erreur : toast d'erreur sans HX-Trigger (messages constants, le mot de passe n'apparaît jamais)
```
Côté interface (`lightning/templates/nodes.gohtml` et `web/templates/nodePage.gohtml`), le bouton 🔓 n'apparaît que sur les nœuds `locked` et ouvre une `<dialog>` qui demande le mot de passe ; le bouton 🆕 (nœud `non_existing`) ouvre de la même façon la `<dialog>` de création de wallet.
La requête part directement vers `/api/v1/lightning/wallet/unlock` (ou `/create`, même origine). Quelle que soit la réponse, la dialogue se ferme une fois la requête terminée (`htmx:afterRequest` dans `web/static/js/generic.js`, voir « Dialogues »), pour que le toast ✅ ou ❌ reste visible.

Création du wallet (`POST /api/v1/lightning/wallet/create`) :
```
POST /api/v1/lightning/wallet/create          (id, password, confirm dans le corps uniquement)
  → http/lightning.HandleCreateWallet         valide l'id ; password et confirm lus avec PostFormValue
  → application.NodeService.CreateWallet      ValidateNewWalletPassword : vide → 400, < 8 octets → 400, différents → 400
      → NodeInspector.GetWalletState          erreur → 500, pas de création ; état autre que non_existing → ErrWalletAlreadyExists (400)
  → port WalletGateway.Create                 ← grpc/lnd.Gateway : lnrpc.WalletUnlocker/GenSeed puis InitWallet (sans passphrase aezeed, sans récupération)
      "wallet already exists" (InitWallet)       → ErrWalletAlreadyExists (400) ; autre erreur → 500
      le macaroon admin renvoyé par InitWallet est ignoré (LND l'écrit sur le disque, les sidecars le diffusent)
  ← succès : seed de 24 mots (`domain.RecoverySeed`, dont `fmt` n'affiche jamais les mots) ; follow comme pour l'unlock
    HTMX : HX-Trigger: wallet-created + walletSeed.gohtml (dialogue #wallet-seed-dialog, ouvert automatiquement)
    JSON : {"mnemonic":[…24 mots…]}
    toutes les réponses : Cache-Control: no-store ; erreurs constantes, ni le mot de passe ni les mots n'apparaissent dans les logs ni dans les erreurs
```
La seed n'est affichée qu'une fois, dans la réponse de cette requête : elle n'est ni journalisée, ni publiée sur le bus, ni conservée. Le dialogue ne mémorise pas l'historique htmx (`hx-history="false"`) et est retiré du DOM à sa fermeture (`data-remove-on-close`, `web/static/js/generic.js`). L'utilisateur doit la noter lui-même : il n'y a pas de deuxième saisie pour la vérifier.

En cas de succès (déverrouillage ou création), `application.NodeService` démarre un suivi asynchrone (`follow`, borné à 2 min) : il s'abonne à `lnrpc.State/SubscribeState` et publie un événement SSE `node-state` (audience `all`, donnée = l'id du nœud) à chaque changement d'état, ce qui déclenche `node-state-changed` côté client (pont dans `web/templates/layout.gohtml`) et rafraîchit la liste des nœuds et le panneau bloqué du nœud sélectionné. Une fois l'état `server_active` atteint, le suivi sonde `GetInfo` toutes les secondes jusqu'à succès (le temps que le macaroon atteigne l'api via les sidecars) puis notifie l'initiateur (`message`/✅ "prêt") ; en cas d'échec ou de timeout, l'initiateur reçoit une erreur (❌) et peut rafraîchir manuellement. La commande `lncli ... unlock` reste possible en parallèle, mais un changement d'état déclenché hors de l'application n'est pas suivi (pas d'abonnement permanent) : le bouton Rafraîchir du panneau bloqué couvre ce cas.

Le panneau du nœud sélectionné (`GET /node/panel`) fait une lecture d'état (`application.NodeService.GetAvailability`) avant de choisir son contenu : `usable` affiche le panneau complet habituel, tout autre statut (`locked`, `no_wallet`, `starting`, `unreachable`) affiche un panneau bloqué (`#node-unavailable`) avec le seul appel à action pertinent (déverrouiller, créer le wallet, ou, pour le nœud d'amorçage avec une seed, un lien vers `/setup/node`) et un bouton Rafraîchir, sans charger les sections (solde, canaux, info, uri) ni les formulaires.

## Exemple de flux : fermeture d'un canal
```
POST /api/v1/lightning/channel/close           (id, channelPoint = "txid:index", force optionnel, défaut false ; dans le corps uniquement)
  → http/lightning.HandleCloseChannel        ParseForm ; valide l'id ; force vide → false, sinon strconv.ParseBool (400 si invalide)
  → application.ChannelService.CloseChannel
      1. domain.ParseChannelPoint            format invalide → ErrInvalidChannelPoint (400), pas d'appel LND
      2. port ChannelGateway.ListChannels    erreur → 500, pas de fermeture
      3. pré-contrôle sur le canal trouvé :
           absent → ErrChannelNotFound (400)
           pending_open, closing, force_closing → ErrChannelNotClosable (400)
           inactive et force=false → ErrChannelPeerOffline (400)
  → port ChannelGateway.CloseChannel     ← grpc/lnd.Gateway : lnrpc.Lightning/CloseChannel (flux)
      lit seulement la première mise à jour (ClosePending ou ChanClose) → txid
          txid : octets inversés puis encodés en hex (convention de chainhash)
      erreur RPC, erreur de réception ou autre type de mise à jour → 500
      le flux est ensuite annulé ; LND poursuit la fermeture seul
  ← succès : 200 JSON {"closingTxId"} ; HTMX : toast "Channel closing, tx <8 premiers caractères>" ; HX-Trigger: channel-closed (aussi hors HTMX)
    erreur métier : 400 avec message constant, sans HX-Trigger ; autre erreur : 500 "Unable to close the channel."
```

Le solde est lu par `GET /api/v1/lightning/balance` :

```
http/lightning.HandleGetBalance → application.NodeService.GetBalance
  → NodeInspector.GetWalletState ; état non prêt → ErrWalletNotReady (400), sans appel au gateway
  → WalletGateway.GetBalance ← grpc/lnd.Gateway : WalletBalance puis ChannelBalance (une erreur → 500 "Unable to get the balance.")
```

Le total (`Balance.TotalSat`) = on-chain confirmé + non confirmé + local des canaux ouverts + unsettled local + pending-open local. Les fonds des canaux en cours de fermeture (limbo) ne sont pas comptés. `lockedSat` et `reservedAnchorSat` sont informatifs : ils ne sont ni ajoutés ni retranchés du total.

Le fragment HTMX `balance.gohtml` (`http/lightning/templates`) affiche trois sections (on-chain avec ₿, canaux avec ⚡, total) en `dl`/`dt`/`dd`, chiffres en police monospace. Chaque montant en sat est suivi d'une valeur approximative en BTC (`≈ X.XX BTC`, arrondie à 2 décimales par le helper de template `formatBTC`, `templates.go`). Les attributs `data-*` des montants sont inchangés ; les emoji sont décoratifs (`aria-hidden`).

Les canaux sont lus par `GET /api/v1/lightning/channels` (`grpc/lnd.Gateway.ListChannels` : `ListChannels` puis `PendingChannels`) :

| Source LND | Statut | Fermable |
|------------|--------|----------|
| `ListChannels`, `active` vrai / faux | `active` / `inactive` | oui |
| `PendingOpenChannels` | `pending_open` | non |
| `WaitingCloseChannels` | `closing` (transaction de fermeture diffusée, non confirmée) | non |
| `PendingForceClosingChannels` | `force_closing` (fermeture forcée confirmée, fonds bloqués le temps du délai CSV) | non |

`PendingClosingChannels` (déprécié) est ignoré. Un point de canal que LND renvoie mais qui n'est pas parsable fait échouer la liste (500) au lieu d'être omis.

Limites connues de la fermeture :
- Le suivi s'arrête à la diffusion : le canal reste `closing` tant que la transaction n'est pas confirmée (sur simnet, il faut miner des blocs, par exemple `btcctl --simnet generate`). Le statut n'est pas suivi par SSE.
- La fermeture coopérative attend la réponse du pair avant de répondre à la requête, et aucun timeout n'est appliqué : avec un pair muet, la requête reste ouverte.
- Pas de `NoWait`, ni de taux de frais, de cible de confirmation ou d'adresse de livraison personnalisés. Une fermeture coopérative avec des HTLC en attente échoue côté LND (500).
- L'état peut changer entre le pré-contrôle et la fermeture ; LND renvoie alors une erreur (500).
- Côté interface, la section « Channels » du panneau (`web/templates/nodePanel.gohtml`) charge `/api/v1/lightning/channels` à la sélection d'un nœud et se rafraîchit sur `channel-closed`. La colonne du pair est un en-tête de ligne (`<th scope="row">`), avec les ids RGAA rendus côté serveur. Les boutons de fermeture (coopérative, forcée) demandent confirmation dans une fenêtre modale : `hx-confirm` est intercepté par le gestionnaire global `htmx:confirm` de `infra/http/web/static/js/generic.js`, qui ouvre le `<dialog id="confirm-dialog">` de `web/templates/layout.gohtml`. Ces boutons n'apparaissent que sur les canaux `active` / `inactive`.

## Exemple de flux : paiement d'une facture
```
POST /api/v1/lightning/payment
  → http/lightning.HandleMakePayment        valide l'id (domain.ParseNodeID) et la requête ; destinataire = (cookie lp_sid, en-tête X-Tab-ID)
  → application.ChannelService.Pay(recipient) appelle le port PaymentGateway
  → grpc/lnd.Gateway.PayInvoice             estime les frais (+20 %), ouvre le flux SendPaymentV2 vers LND
  ← 204 / message HTMX "Processing in progress"          (la requête HTTP se termine ici)
  → port PaymentNotifier.Watch(recipient, progress)  ← sse.PaymentNotifier (goroutine sur l'instance qui a reçu la requête)
  → Bus.Publish(Notification)               ← infra/nats.Bus (NATS_URL défini) ou sse.LocalBus
  → chaque instance livre la notification aux clients de son hub SSE qui appartiennent à l'audience
```
Le flux de paiement survit à la requête HTTP (contexte détaché avec `context.WithoutCancel`) ; la connexion gRPC est fermée à la fin du flux.

## Notifications SSE

Les notifications arrivent par `GET /api/v1/stream-event`, ouvert par l'extension `sse` de htmx dans le `<div>` de `layout.gohtml`. Chaque instance de l'API a son hub (`infra/sse.Hub`) qui garde les clients connectés à cette instance, identifiés par le couple `(sid, tab)`.

### Audiences
| Audience | Destinataires | Utilisée par |
|----------|---------------|--------------|
| `tab` (`sid` et `tab`) | un onglet d'un navigateur | paiement, si `X-Tab-ID` est un identifiant valide |
| `session` (`sid`) | tous les onglets d'un navigateur | paiement sans `X-Tab-ID` valide |
| `all` | tous les clients | événement `node-state` (changement d'état d'un nœud après unlock ou création) |

Un onglet n'est jamais reconnu par son seul identifiant : un client reçoit une notification `tab` seulement si son cookie de session correspond aussi. Un client sans identifiant d'onglet ne reçoit que les audiences `session` et `all`.

### Identifiants
- **Cookie `lp_sid`** : identifie le navigateur, ce n'est pas une authentification (celle-ci est le cookie `lp_auth`). Il est posé par le middleware `common.WithSession` sur toutes les routes de l'application (pages, fragments, JSON, SSE, assets, 404), pas sur les routes ops. Valeur : 128 bits aléatoires en hexadécimal ; `HttpOnly`, `SameSite=Lax`, `Path=/`, sans `Expires` (durée de la session du navigateur), sans `Secure` (l'application est servie en HTTP). Un cookie absent ou invalide est remplacé.
- **Identifiant d'onglet** : 128 bits aléatoires en hexadécimal, généré par `web.RenderPage` à chaque rendu complet de page. Le layout le met dans `sse-connect="/api/v1/stream-event?tab=…"` et dans `hx-headers` (`X-Tab-ID`) sur `<body>`, donc sur toutes les requêtes htmx. Une requête sans identifiant valide n'a pas d'audience `tab`. Recharger la page donne un nouvel identifiant, et le flux est rouvert avec.

### Découpage de l'historique htmx
Le bloc qui ouvre le flux SSE, et la zone `#notifications` qui reçoit ses messages, sont placés **hors** de l'élément `hx-history-elt`, qui englobe l'en-tête, le menu et `#result`. Les notifications ne sont donc jamais dans le cache d'historique. htmx ne restaure que le contenu intérieur de cet élément lors d'un retour arrière : le flux et son identifiant d'onglet restent donc ceux de la page courante. Sans ce découpage, un retour arrière (cache manqué, ou page restaurée depuis le cache d'historique) rouvrait le flux avec un autre identifiant, et l'onglet ne recevait plus ses paiements. Le cache d'historique (partagé par les onglets) ne contient pas d'identifiant d'onglet. Le rendu d'un retour arrière génère quand même un identifiant, ignoré par htmx. `integration/history_test.go` vérifie la structure du layout.

### Événements
- `init` : envoyé à l'ouverture du flux (le flux est enregistré dans le hub avant cet événement).
- `message` : une mise à jour de paiement, envoyée comme notification HTML (voir « Rendu des notifications »). Niveau : `SUCCEEDED` → succès, `FAILED` → erreur, `INITIATED`, `IN_FLIGHT` et `UNKNOWN` → information. Code (`data-code`) : `SUCCEEDED` → `payment-succeeded`, `FAILED` → `payment-failed`, les autres statuts n'en ont pas. Le texte d'un `FAILED` ajoute la raison lisible à la ligne de résumé (`FailureReason`, p. ex. « insufficient balance », « no route to the destination », « timed out »).
- `error` : erreur du flux de paiement, envoyée comme notification d'erreur (`role="alert"`, code `payment-failed`) à la même audience que les mises à jour. Le texte n'est jamais l'erreur brute du flux : « This invoice has expired. » ou « This invoice is already paid. » pour ces deux cas, « The payment failed. » pour les autres. L'erreur brute n'est que journalisée (voir « Erreurs »).
- `node-state` : changement d'état d'un nœud (suivi de l'unlock ou de la création, voir « Exemple de flux : déverrouillage du wallet »). Audience `all`, donnée = l'id du nœud, texte brut échappé (pas une notification). Il est écouté par `#node-state-signal` (`layout.gohtml`), qui le transforme en événement de page `node-state-changed` (liste des nœuds, panneau bloqué).
- Les événements `message` et `error` sont écoutés par le même élément `#notifications` (`sse-swap="message,error"`).
- Un commentaire `: ping` est envoyé toutes les 25 s pour garder la connexion ouverte. Le HTML de chaque notification est ramené sur une seule ligne (retours à la ligne remplacés par des espaces) pour tenir dans une trame SSE.

### Rendu des notifications
- Une notification est rendue par `common.RenderNotification(level, code, message)` à partir de `common/templates/notification.gohtml`. Les toasts HTTP (`HTMXMessageOk` / `HtmxMessageKo`, via `success.gohtml` et `error.gohtml`, code vide) et les messages SSE (`stream_handler.go`, qui passe `Notification.Code`) passent par ce même composant.
- Le code (`sse.Code`, vide si absent) est rendu en attribut `data-code` sur `[data-notification]`. Il est lisible par le client sans parser le texte. Codes actuels : `payment-succeeded` et `payment-failed` (voir « Événements »).
- Action déclarative sur les codes : un élément `data-clear-on="<codes>"` (liste séparée par des espaces) est vidé quand une notification porte un de ces codes. `generic.js` (`clearFieldsOnCode`, appelé par l'observateur de `#notifications`) fait ce travail. Seul `#invoice-pay` (`nodePanel.gohtml`) l'utilise, avec `payment-succeeded` : la facture est vidée après un paiement réussi, et gardée après un échec pour être rejouée.
- Le layout embarque deux `<template>` (`notification-template-info` et `notification-template-error`, rendus par `common.NotificationTemplate`) hors de `hx-history-elt`. `generic.js` (`showClientNotification`) les clone pour les toasts créés côté client : la copie dans le presse-papiers affiche « Copied to clipboard. » (info, 2 s) ou une erreur si l'API du presse-papiers est indisponible. Ces toasts n'ont pas de `data-code`.
- Les toasts HTTP sont des éléments `hx-swap-oob="beforeend:#notifications"` ; ils s'empilent, le nouveau en bas.
- `sse.Level` : `info` (défaut, aussi pour un niveau vide ou inconnu), `success`, `error`. Le champ `Data` d'une notification reste du texte brut : le HTML est produit au moment du rendu, et le message est échappé par `html/template`.
- Une notification `error` porte `role="alert"` ; les autres n'en ont pas.
- Chaque notification a un bouton ✕ (`data-notification-close`). Elle se ferme seule après 10 s, sauf pendant qu'elle est survolée ou qu'un élément du bloc a le focus ; quitter le survol ou le focus relance un délai de 10 s (`web/static/js/generic.js`).
- `#notifications` est un élément `role="log"` en `aria-live="polite"`, nommé « Notifications ». Il est dans le bloc `sse-connect` et hors de `hx-history-elt`, et n'est jamais remplacé.

### Dialogues
- Les actions de la page « Node » ont des dialogues natifs `<dialog>` ouverts avec `showModal()` :
  - `#peer-dialog` (« Connect peer ») : formulaire `POST /api/v1/lightning/peer` (`uri`), et `#channel-dialog` (« New channel ») : `POST /api/v1/lightning/channel` (`pubKey`, `amount` ≥ 20000). Les deux boutons d'ouverture ont `data-open-dialog="<id>"` et sont dans la section « Channels » de `nodePanel.gohtml`. Les formulaires ont `hx-swap="none"`.
  - `#unlock-dialog` (🔓, `nodePage.gohtml`) et `#create-wallet-dialog` (🆕, `nodePage.gohtml`) suivent la même fermeture. `#wallet-seed-dialog` (fragment de la création) s'ouvre seul (`data-auto-open`) et est retiré du DOM à la fermeture. `#confirm-dialog` (`layout.gohtml`) n'a pas de formulaire : `generic.js` l'ouvre à la place de `hx-confirm` et n'émet la requête qu'après confirmation.
- Un formulaire dans un dialogue ouvert ferme ce dialogue à la fin de sa requête, succès ou échec, pour que le toast ne soit pas caché par le fond modal. Les valeurs saisies sont conservées sur échec.
- Après un succès, le formulaire est vidé (`hx-on="channel-opened: this.reset()"`, `hx-on="peer-added: this.reset()"`) ; les listes de canaux, le solde et les infos du nœud se rechargent sur `channel-opened` et `peer-added` (`HX-Trigger` côté HTMX uniquement).
- Fermer un dialogue avec Échap ou « Cancel » ne déclenche aucune requête.

Un client dont le tampon est plein (16 notifications en attente) ne reçoit pas la notification : elle est perdue et journalisée, le hub ne bloque jamais.

### Bus : `LocalBus` ou NATS
- `NATS_URL` vide (`go run`, tests) : `sse.LocalBus` livre directement au hub de l'instance. Une seule instance peut alors servir les notifications.
- `NATS_URL` défini (compose, Kubernetes) : `infra/nats.Bus` publie sur NATS (core, sans persistance) et s'abonne à `lp.notify.>`. Chaque instance livre à ses clients ce qu'elle reçoit, y compris ses propres publications. Sujets : `lp.notify.all`, `lp.notify.session.<sid>`, `lp.notify.tab.<sid>.<tab>`. Le message est un JSON `{"audience":{"kind","sid","tab"},"event","data","level"}` (`level` absent si vide). `data` est du texte brut ; le HTML est produit par l'instance qui livre au client.
- Au démarrage, si NATS est injoignable, l'API s'arrête avec une erreur (code de sortie non nul). Ensuite, la connexion est rétablie sans limite de tentatives (`MaxReconnects(-1)`) ; les notifications publiées pendant la coupure sont perdues.
- **`/ready`** (port ops) répond `503` tant que la connexion à NATS n'est pas `CONNECTED`, et `200` sinon. `/health` ne dépend pas de NATS. Conséquence : une panne de NATS retire **toutes** les instances de l'API du trafic (Kubernetes n'envoie plus de requêtes aux pods non prêts, via l'ingress aussi) : les pages et les écrans de nœuds ne répondent plus, pas seulement les notifications. Une coupure plus courte que le délai de sondage (3 échecs à 10 s par défaut) ne retire pas les pods.

### Annonce des blocs minés (`btcd-miner`)
- Le sidecar `sidecar-btcd` lancé avec l'argument `mine` (conteneur `miner` du pod `btcd` sur Kubernetes, service `btcd-miner` avec compose) mine un bloc sur simnet toutes les `MINER_INTERVAL` (défaut `10m`, dans les deux environnements ; `0` désactive). Il appelle `generate 1` en JSON-RPC sur btcd (HTTPS, certificat `rpc.cert` partagé par le volume de btcd), puis lit la hauteur de ce hash avec `getblockheader`. Le premier bloc arrive après un intervalle complet, pas au démarrage.
- Après chaque bloc, il publie une notification sur `lp.notify.all` (donc livrée à tous les clients connectés, sur chaque instance de l'API) : `{"audience":{"kind":"all"},"event":"message","data":"New block #<hauteur> mined. The simnet keeps ticking!","level":"info","code":"block-mined"}`. C'est un toast d'information.
- Ce format JSON est un contrat : le sidecar le reproduit dans son propre code (`sidecar/miner/announce.go`), et le test `api/internal/infra/nats/bus_test.go` vérifie qu'il est décodé en `sse.Notification`. Un changement des tags JSON de `sse.Notification` doit être répercuté dans les deux.
- Au démarrage, avec `MINER_BOOTSTRAP_HEIGHT` (`1500` dans les deux environnements ; non défini ou `0` désactive), le mineur attend que btcd réponde puis mine, par lots de 100 (`generate`), les blocs manquants pour atteindre cette hauteur, avant la boucle périodique. Il se base sur la hauteur de la chaîne, donc un redémarrage ne mine pas plus. Ces blocs ne sont pas annoncés. Une erreur est journalisée et la boucle périodique démarre quand même.
- Sans `NATS_URL` (`go run`), le bloc est miné sans annonce. Les blocs minés à la main (`btcctl generate`) ne sont pas annoncés.
- L'API n'a pas de changement pour ce mineur : c'est un second éditeur sur `lp.notify.all`.

### Limites
- Pas de persistance ni de rejeu : une notification n'atteint que les clients connectés au moment de la publication. Pas de `Last-Event-ID`.
- NATS n'a ni authentification ni TLS (hors périmètre pour l'instant). Tout pod qui atteint `nats:4222` peut lire les notifications, avec leurs identifiants, et publier des notifications que les pages affichent (texte échappé, pas de HTML).
- La goroutine qui suit un paiement tourne sur l'instance qui a reçu la requête : si cette instance s'arrête, les notifications suivantes de ce paiement sont perdues (d'après le code, non testé sur le cluster). Le suivi d'un unlock ou d'une création de wallet (`follow`) a la même limite, et s'arrête au bout de 2 min.
- Chaque instance reçoit toutes les notifications et filtre localement : acceptable à cette échelle.

## Base de données
PostgreSQL : `accounts` (un nœud par compte au plus), `sessions`, `setup_state` (ligne unique), `setup_codes` et `node_credentials` (macaroons des utilisateurs, supprimés avec leur compte) ; la table de démonstration `users` est supprimée par la migration `0002`. Migrations golang-migrate dans `migrations/`, exécutées au démarrage de l'API. Les tests des adaptateurs ne tournent qu'avec `TEST_POSTGRES_DSN`.
Connexion via `POSTGRES_DSN`. Déployée par Helm (Bitnami) sur Kubernetes (`make deploy-postgres`) et par un service `postgres` dans `docker-compose.yml`.

## Tests
- Unitaires par couche : domaine, application (ports mockés), `grpc/lnd` (clients LND mockés via `testsupport.GrpcClientFactoryMock`).
- Intégration (`integration/`) : vrai routeur, vrais services et adaptateurs, repositories et clients LND mockés (`TestHarness`), JSON et HTMX.
- Architecture : `archtest`.

## Erreurs
`exception.NewError(message, cause)` crée une `*AppError` qui mémorise `fichier:ligne` et la cause ; la chaîne s'affiche niveau par niveau
dans les logs (`common.LogException`) et reste compatible avec `errors.Is` / `errors.As`.

### Erreurs LND lisibles
Le texte brut d'une erreur LND (gRPC) n'est jamais affiché. Chaque adaptateur LND le traduit en sentinelle du domaine, puis chaque présentateur (réponse HTTP ou notification SSE) en message lisible :
- `grpc/lnd` (`gateway_errors.go`, `toDomainError` avec des tables `lndErrorRule` par opération) : recherche une sous-chaîne du message LND, la première qui correspond donne la sentinelle. Le texte LND reste dans le message journalisé, jamais dans la sentinelle.
  - `AddPeer` : « already connected to peer » → `ErrPeerAlreadyConnected` ; « connection refused », « i/o timeout », « no route to host », « no such host » → `ErrPeerUnreachable`.
  - `OpenChannel` : « not enough witness outputs » → `ErrInsufficientFunds` ; « is not online » → `ErrPeerNotOnline`.
  - Paiement (`PayInvoice` et flux de suivi) : « invoice expired » → `ErrInvoiceExpired` ; « invoice is already paid » → `ErrInvoiceAlreadyPaid`. La fin normale du flux (`io.EOF`) n'est pas une erreur.
- Réponse HTTP (`http/lightning/handlers.go`, `errorMessages` avec `userMessage`) : une sentinelle reconnue répond 400 avec le message lisible (toast ❌ en HTMX, même texte en texte brut hors HTMX). Une autre erreur garde son message générique et son statut (500).
- Notification SSE (`sse/payment_notifier.go`, `paymentErrorMessage`) : expiration et facture déjà payée ont leur message ; toute autre erreur du flux donne « The payment failed. ». Une erreur de flux, reconnue ou non, ne montre jamais son texte brut.

Pour ajouter une erreur : une ligne dans la table `lndErrorRule` de l'opération concernée, puis une ligne dans `errorMessages` si la réponse HTTP doit la nommer, ou un cas dans `paymentErrorMessage` pour une notification de paiement.

## Limites connues

Le playground tourne sur simnet. Risques connus et acceptés, en particulier pour les routes `POST /api/v1/lightning/wallet/unlock` et `POST /api/v1/lightning/wallet/create` :
- **Pas de limitation de débit**, y compris sur `/login` et `/setup`. Les wallets sont des wallets simnet sans valeur, et le déverrouillage ne déplace aucun fonds.
- **Mot de passe transmis en HTTP clair** entre le navigateur et l'API. `docker-compose.yml` publie `3000:8080` (port app) sur toutes les interfaces, et l'ingress Kubernetes n'a pas de section `tls:`. Ne pas exposer l'application en dehors de la machine locale.
- **Seed en HTTP clair** : la réponse de la création contient les 24 mots, en clair, sur le même lien que le mot de passe. Une création sur un nœud accessible par le réseau révèle donc le wallet à qui écoute ce lien.
- **Mot de passe conservé en mémoire** sous forme de `string` Go, donc non effaçable.
- **Messages d'erreur LND** : l'API reconnaît certaines réponses par leur texte : au déverrouillage (`invalid passphrase`, `already unlocked`, `wallet not found`) et au changement d'alias/couleur sans modification (`unable to detect any new values to update the node announcement`, traité comme un succès). Elle vise LND v0.21 ; ces textes sont supposés et restent à vérifier sur un nœud réel (contrôles M5 et M6 de la montée de version, voir le README). Une autre version peut les changer.
