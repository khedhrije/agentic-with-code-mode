# Code Mode Agent — POC

Un agent de chat qui fonctionne en **Code Mode** : au lieu d'exposer les outils
MCP un par un au LLM, le modèle écrit un **programme JavaScript** qui les
découvre, les enchaîne, filtre et agrège dans un bac à sable isolé. Seul le
résultat utile remonte dans son contexte.

Inspiration : Cloudflare [*Code Mode: the better way to use MCP*](https://blog.cloudflare.com/code-mode/),
Anthropic [*Code execution with MCP*](https://www.anthropic.com/engineering/code-execution-with-mcp),
et [gtoxlili/codemode-go](https://github.com/gtoxlili/codemode-go) (conception
seule, aucune dépendance).

## Documentation

- `ARCHITECTURE.md` — hexagone, ports et adaptateurs, comment changer de métier
- `internal/guard/README.md` — **référence du système de garde-fous** (contrat JEV, 5 portes, invariants) à lire pour tout agent IA intervenant sur les portes
- `PROMPT_GARDE_FOUS.md` — plan d'origine des garde-fous (13 étapes)

## Stack

Go (Gin, Viper, zerolog, sqlx + pgx, golang-migrate), PostgreSQL, MCP via le
SDK officiel `modelcontextprotocol/go-sdk` (protocole 2026-07-28, Streamable
HTTP), LLM DeepSeek (API compatible OpenAI, function calling + streaming),
bac à sable **goja** derrière une interface `Engine`, React + TypeScript +
Vite (TanStack Query, Markdown + coloration syntaxique).

## Architecture

```mermaid
flowchart LR
    subgraph frontend-net["réseau frontend"]
        web["web (React, :5173)"]
    end
    subgraph backend-net["réseau backend"]
        api["api (Gin, :8080)\nagent + catalogue + approbations"]
        crm["mcp-crm (:8082)\n~20 outils lecture + écriture"]
        billing["mcp-billing (:8083)\n~8 outils facturation"]
        pg[("postgres\nschema app + biz")]
    end
    subgraph sandbox-net["réseau sandbox-net (internal: true, sans sortie Internet)"]
        sbx["sandbox (:8081)\ngoja, une VM par exécution"]
    end
    deepseek[["DeepSeek API\nhttps://api.deepseek.com"]]

    web -- "SSE (POST /messages)" --> api
    api -- "MCP Streamable HTTP" --> crm
    api -- "MCP Streamable HTTP" --> billing
    api -- "SQL" --> pg
    crm -- SQL --> pg
    billing -- SQL --> pg
    api -- "POST /v1/execute (NDJSON)" --> sbx
    sbx -- "POST /internal/tool-call (callback RPC)" --> api
    api -- "chat completions (SSE)" --> deepseek
```

L'agent n'expose au modèle que **3 outils** (schéma « search and execute ») :

| Outil | Rôle |
|---|---|
| `search_tools(query)` | recherche plein texte Postgres sur le catalogue (nom, description, serveur) |
| `describe_tools(names[])` | déclarations TypeScript générées depuis les JSON Schemas (entrées **et** sorties via `outputSchema`), doc en commentaires |
| `execute_code(code)` | exécute un script `await tools.<serveur>.<outil>(args)` dans le bac à sable |

Les noms MCP sont normalisés en identifiants JS (`my-server.list-items` →
`my_server.list_items`) via une table de correspondance. Seuls `return` et
`console.log` remontent au modèle, tronqués avec marqueur explicite. En cas
d'erreur, le modèle reçoit le type, le message et la ligne fautive, et dispose
de 3 essais par tour.

## Modèle de sécurité (3 couches)

**Couche 1 — le langage (service `sandbox`).** Une VM goja neuve par
exécution, sans état partagé. Seuls `tools` (proxy RPC), `console` (capturé),
`sleep(ms)` (borné) et les builtins existent : pas de `require`, `process`,
fichiers, réseau ou timers libres — goja n'est pas Node, l'absence est
structurelle. Boucle d'événements minimale pour `async/await` ; chaque appel
`tools.*` est renvoyé à `api` par RPC, le bac à sable ne contacte jamais MCP
directement. Limites : wall clock et budget compute JS distincts
(`vm.Interrupt`), nombre d'appels d'outils, taille du code, taille cumulée
des données échangées, mémoire (`debug.SetMemoryLimit` + limite conteneur).

**Couche 2 — le conteneur (la vraie frontière).** Réseau Docker
`internal: true` dont le seul pair est `api`. Utilisateur non-root, système
de fichiers en lecture seule, `cap_drop: [ALL]`, `no-new-privileges`, profil
seccomp par défaut, limites `mem_limit`/`cpus`/`pids_limit`. Un dépassement
tue le processus et Docker (politique `restart`) le relance. Aucun secret dans
ce conteneur : les identifiants MCP et la clé DeepSeek restent dans `api` ;
le sandbox ne détient qu'un jeton d'exécution **one-shot** lié à
`execution_id`.

**Couche 3 — les contrôles côté `api`.** Liste blanche d'outils par
conversation ; outils d'écriture (`readOnlyHint: false`) soumis à validation
humaine (demande en base, poussée en SSE, expiration configurable) ; audit
complet : code exécuté, chaque appel d'outil (arguments, durée, taille),
erreurs, volumes.

## Démarrage

```bash
cp .env.example .env   # renseigner APP_LLM_API_KEY
make up                # postgres, mcp-crm, mcp-billing, sandbox, api
make seed              # base métier de démo (schema biz) + catalogue
make up-web            # + frontend (http://localhost:5173)
```

Vérifications utiles :

```bash
curl -s localhost:8180/healthz | jq
curl -s localhost:8180/readyz | jq
curl -s 'localhost:8180/api/tools?q=refund' | jq
curl -N -X POST localhost:8180/api/conversations/<id>/messages \
     -H 'content-type: application/json' -d '{"content":"Combien de tickets ouverts ce mois-ci ?"}'
```

## Schéma de données (base `app`)

`conversations`, `messages` (tokens prompt/completion/cache depuis `usage`),
`executions` (code, résultat, logs, volumes bac à sable vs modèle),
`tool_calls` (arguments, durée, taille, statut), `approvals`,
`tool_catalog` (cache + index de recherche `tsvector`).
La base métier de démo vit dans le schéma `biz` : ~2 000 clients,
~50 000 commandes, ~10 000 tickets, produits, factures.

## Tests

```bash
make test      # go test -race (les tests DB sautent sans APP_TEST_DB_DSN)
make test-db   # idem contre le postgres docker
make lint      # go vet + gofmt
```

Couverture : évasions du bac à sable (accès interdits, boucle infinie,
allocation massive, pollution de prototype), génération TypeScript,
normalisation des noms, boucle d'agent avec un faux LLM, flux d'approbation.

## Limites connues du POC

- **goja n'a pas de compteur d'instructions** : les budgets compute/mémoire
  sont des lignes de tripes échantillonnées, pas des plafonds durs — la couche
  conteneur reste la frontière réelle (cf. codemode-go pour la même
  approche assumée).
- Pas d'authentification sur l'API ni de multi-utilisateurs : les
  approbations sont « l'utilisateur du navigateur », sans identité.
- Sandbox mono-instance, en mémoire : pas de file d'attente ni de
  re-démarrage d'exécution après crash de `api`.
- Le catalogue est synchronisé au démarrage et via `make seed` ; pas de
  `tools/list_changed` réactif.
- Le seeder est déterministe (prévisible) — données de démo uniquement.
- Aucun TLS interne ; les ports MCP sont publiés sur l'hôte uniquement pour
  l'inspection pendant le développement.
