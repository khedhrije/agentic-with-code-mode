# Architecture

Architecture hexagonale : le cœur (domaine + boucle agent + garde-fous)
ne connaît l'infrastructure que through des ports (interfaces). Les
adaptateurs (LLM, JEV, MCP, Postgres, bac à sable, HTTP) branchent
derrière.

```
                        ┌─────────────────────────────┐
                        │        cmd/api (main)       │  composition root
                        └──────────────┬──────────────┘  câble ports↔adaptateurs
                                       │
   ┌─────────────────── CŒUR (aucune dépendance infra) ───────────────────┐
   │                                                                     │
   │  internal/domain   politique métier : persona, périmètre, refus,   │
   │                     avis — LA SEULE description du métier          │
   │  internal/agent    boucle Code Mode, 3 outils modèle, événements   │
   │  internal/guard    5 portes, questions JEV, analyse statique       │
   │                     (règles structurelles, pas métier)             │
   │                                                                     │
   │  Ports (interfaces, côté consommateur) :                           │
   │    agent.LLM, agent.CodeRunner, agent.Store, agent.ToolSearcher,   │
   │    agent.MCPCaller, agent.ApprovalGate, agent.GuardGate,           │
   │    guard.Judge                                                      │
   └─────────────────────────────────────────────────────────────────────┘
                                       │
   ┌────────────────────────── ADAPTATEURS ──────────────────────────────┐
   │  internal/llm        DeepSeek (streaming)        → agent.LLM        │
   │  internal/jev        TypeSafe System One         → guard.Judge      │
   │  internal/mcpclient  protocole MCP 2026-07-28    → agent.MCPCaller  │
   │  internal/catalog    sync outils + FTS + TS      → ToolSearcher     │
   │  internal/store      Postgres (sqlx + migrate)   → agent.Store      │
   │  internal/sandbox    goja local / conteneur      → CodeRunner       │
   │  internal/api        Gin + SSE (transport)       → HTTP             │
   │  internal/approval   modale d'approbation        → ApprovalGate     │
   └─────────────────────────────────────────────────────────────────────┘
```

## Remplacer les connecteurs MCP

Les outils métier sont découverts dynamiquement (`tools/list` au
démarrage, catalogue en base, FTS sur les descriptions, arbre
`tools.<serveur>.<outil>` généré). Changer de métier ne touche **pas**
le cœur :

| Étape | Fichier | Action |
|---|---|---|
| 1 | `.env` | `APP_MCP_SERVERS=[{"name":"<nouveau>","url":"http://…/mcp"}]` |
| 2 | `docker-compose.yml` | remplacer les services `mcp-*` |
| 3 | `.env` (optionnel) | `APP_DOMAIN_SCOPE`, `APP_DOMAIN_EXAMPLES`, `APP_DOMAIN_IDENTITY` — périmètre du garde-fou et persona |
| 4 | `internal/domain/policy.go` (optionnel) | nouveau `Policy` complet si la voix métier change (prompt, refus, avis) |

Les annotations MCP pilotent le reste : `readOnly: false` marque un
outil comme écriture → approbation humaine automatique ; les schémas
d'entrée/sortie deviennent les déclarations TypeScript du modèle.

Ce qui ne change jamais : la boucle agent, les 5 portes du garde-fou
(leurs règles sont structurelles — opérations en masse, contournement,
sur-demande de données, PII — indépendantes du métier), le bac à sable,
le frontend.

## Orientation des dépendances

- `domain` n'importe rien.
- `agent` et `guard` importent `domain`, jamais un adaptateur direct.
- Les adaptateurs importent `agent`/`guard`/`domain` (pour les types et
  interfaces), jamais l'inverse.
- `cmd/api` est le seul endroit où ports et adaptateurs se rencontrent.
