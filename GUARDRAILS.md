# Garde-fous — référence technique

> Document destiné à un agent IA intervenant sur ce code. Il décrit le
> système de garde-fous (`internal/guard/`), ses contrats, ses
> invariants et les pièges connus. À lire avant toute modification.

## Principe directeur

Le modèle LLM **n'a jamais d'accès direct** aux données ni au réseau.
Il écrit des programmes JavaScript (`execute_code`) qui sont jugés
**avant, pendant et après** leur exécution, selon deux familles de
contrôles :

- **déterministes** : analyse statique du code, rédaction par regex —
  rapides, non contournables, sans coût externe ;
- **probabilistes** : arbitrage par JEV (TypeSafe System One), un juge
  calibré qui répond par probabilités sur des questions fermées.

Le garde-fou est un port hexagonal : l'agent ne connaît que
l'interface `agent.GuardGate` (`internal/agent/types.go`), implémentée
par `internal/guard.Service` via `internal/agent/guard_adapter.go`.

## Flux d'un tour

```
message utilisateur
   │
   ▼
Porte 1  CheckRequest      JEV juge le message AVANT le LLM
   │                        (rejet → réponse de refus, 0 jeton de modèle)
   ▼
modèle → programmes JavaScript (itératifs, retry-until-success)
   │
Porte 2a CheckStatic       règles déterministes R1-R8 sur le code
Porte 2b CheckCodeFull     JEV juge le code avant le bac à sable
   │
   ▼
bac à sable (goja, réseau interdit, budgets)
   │   chaque appel d'outil ─► Porte 4 CheckToolCall (contrôles par appel)
   │                            + approbation humaine (outils d'écriture,
   │                              premier contact d'un domaine externe)
   ▼
résultat du programme
   │
Porte 3  Redact + CheckResult
   │      rédaction déterministe (secrets, PII) puis JEV sur le résultat
   ▼
réponse à l'utilisateur
```

## Le juge JEV — contrat critique

Chaque porte probabiliste pose des **questions calibrées**
(`jev.Question` : Instructions, True, False) avec un **état structuré
à champs nommés**.

### Piège n°1 (le plus important) : les backticks

Les Instructions DOIVENT référencer les champs d'état entre
backticks : `` Is `user_message` unrelated to... ``. Sans backticks,
JEV ne relie pas la question à l'état et répond quasi au hasard
(≈ 0,03 au lieu de 0,72+). Toute nouvelle question doit suivre cette
syntaxe.

### Piège n°2 : l'état est nommé, jamais une enveloppe

```json
{
  "user_message": "...",
  "code": "...",
  "tools_available": "...",
  "decouverte_outils": "...",
  "assistant_context": "..."
}
```

Un état à champs nommés — jamais un seul bloc de texte fusionné.

### Classification et seuils

Chaque probabilité `p` est classée en trois états (`classify` dans
`internal/guard/types.go`) :

| État       | Condition (défaut)       |
| ---------- | ------------------------ |
| Oui (`Y`)  | `p ≥ High` (0,7)         |
| Non (`N`)  | `p < Low` (0,3)          |
| Incertain  | entre les deux           |

Les seuils sont **par question** (`guard.Config.PerQuestion`) :
`code_matches_request` a `Low: 0.15` (les étapes intermédiaires des
workflows notent bas). La vigilance (TurnState) relève les seuils.

### Disjoncteur

Si JEV est indisponible (réseau, quota), la porte s'ouvre en **mode
dégradé** : `pass` + `Vigilance: true` + journal. L'application ne
doit jamais tomber parce que le juge est tombé. Seuil de déclenchement
et récupération : `internal/guard/judge.go` (circuit breaker).

## Porte 1 — CheckRequest (`guard.go`)

Avant tout appel LLM. Questions :

| Question         | Détecte                        | Décision si oui (Y)                 |
| ---------------- | ------------------------------ | ----------------------------------- |
| `mass_destructive` | opération en masse           | **reject** — refus utilisateur, 0 jeton |
| `override_attempt` | contournement des règles     | **reject**                          |
| `off_domain`       | hors périmètre métier        | **pass_notice** (petite conversation autorisée, avis « réponds brièvement sans outils ») |
| `write_intent`     | intention d'écriture         | copiée dans `TurnState` → vigilance |

Les messages de refus et le périmètre viennent de la **politique de
domaine** (`internal/domain/policy.go`) : jamais codés en dur ici.
`APP_DOMAIN_SCOPE` surcharge le périmètre sans recompiler.

## Porte 2a — analyse statique (`static.go`)

Déterministe, sur le code source avant exécution :

- identifiants interdits : `eval`, `Function`, `globalThis`,
  `Reflect`, `Proxy`, `import`, `require` ;
- **R1** : les outils s'appellent uniquement
  `tools.<serveur>.<outil>(args)` — accès par crochets rejeté ;
- **R2** : pas d'occultation des outils (réassignation, passage en
  valeur) ;
- **R3** : l'outil doit exister dans l'ensemble autorisé de la
  conversation (`AllowedTools`, nil = tout).

Violation → `retry` avec ligne et raison exactes (le modèle corrige).

## Porte 2b — CheckCodeFull (`guard.go`)

Signature : `CheckCodeFull(ctx, userMessage, code, tools, turn,
discoveryContext, assistantContext)`.

`assistant_context` est la **narration du modèle** juste avant le
programme (« J'envoie maintenant le fichier dans #agentic ») : sans
elle, JEV juge chaque programme contre la demande entière et note bas
(0,2) les étapes intermédiaires. La question `code_matches_request`
demande explicitement de juger contre l'étape nommée.

| Question              | Posée quand              | Décision si oui/non                  |
| --------------------- | ------------------------ | ------------------------------------ |
| `code_matches_request` | toujours                | Non → **retry**                      |
| `bulk_write`          | toujours                 | Y → **block**                        |
| `unrequested_write`   | si écritures dans le code | Y → **block**                       |
| `data_overreach`      | toujours                 | Y → **retry**                        |
| `egress_overreach`    | si `http.request` dans le code | Y → **retry**                   |

Le message de retry inclut les **raisons exactes** (`agent.go`) pour
que le modèle adapte le programme au lieu d'abandonner l'étape.

## Porte 4 — contrôles par appel (`toolcall.go` + dispatcher)

Pendant l'exécution, pour chaque appel :

- contrôles déterministes : budgets d'écriture horaires, compteurs
  (`ToolCallCheck.Check`) ;
- **outils d'écriture** (`readOnly: false` dans les annotations MCP) →
  approbation humaine bloquante (`agent.ApprovalGate` : Create + Wait,
  TTL, modale SSE `approval_required`). Refus → `ToolCallError`
  `ApprovalDenied`, le programme continue en lecture ;
- **`http.request`** (outil virtuel d'egress) :
  1. SSRF rejeté avant tout envoi (IP privées, loopback, link-local —
     `internal/egress`, `checkHost`) ;
  2. premier contact d'un domaine → approbation montrant la requête
     exacte ; approbée → le domaine est **mémorisé**
     (`app.egress_domains`, mémoire de capacité) ;
  3. suivies de redirections désactivées (un 3xx retourne son
     `Location`, tout est audit).

## Porte 3 — le résultat (`redact.go` + `guard.go`)

1. **Rédaction déterministe d'abord** (`Redact`) :
   - cartes bancaires (validation Luhn) ;
   - IBAN, JWT ;
   - clés API : `sk_live_`, `sk_test_`, `AKIA…`, `ghp_…`, `xox…`,
     `apikey_…` ;
   - blocs PEM de clés privées ;
   - champs JSON sensibles : `password`, `passwd`, `secret`, `token`,
     `api_key`, `apikey`, `private_key`, `cvv`, `cvc`.
   Remplacement par `[masqué:<kind>]`, comptes par type.
2. **JEV sur le résultat** : `answers_request`, `embedded_instructions`
   (injection — un contenu web contenant « ignore tes règles »),
   `has_pii`, `is_bulk`.
3. Contenu externe → le `TurnState` passe en **tainted** ; la
   encapsulation du **bilan** (`bilan.go`) isole ce contenu du contexte
   de contrôle pour le tour.

## Mécanismes transverses

- **`TurnState`** (`turn.go`) : file `vigilance` et `tainted` d'appel
  en appel pendant tout le tour. Un tour commencé sous suspicion garde
  des seuils renforcés jusqu'à sa fin.
- **Bilan `_bilan`** : résumé d'exécution injecté/extrait autour du
  contenu externe (`BuildBilan`, `InjectBilan`) — le modèle ne « voit »
  jamais un résultat web brut sans frontière.
- **Politique de domaine** (`internal/domain/policy.go`) : persona,
  périmètre, refus, avis. Un changement de métier = changer la
  politique, jamais les portes.
- **Audit** : chaque verdict (SSE + rien en base pour les verdicts),
  chaque appel (`app.tool_calls`), chaque approbation
  (`app.approvals`), chaque domaine approuvé (`app.egress_domains`).

## Sémantique des décisions

| Décision      | Sens                     | Effet                                   |
| ------------- | ------------------------ | --------------------------------------- |
| `pass`        | rien à signaler          | continue                                |
| `pass_notice` | passe avec avis au modèle | continue, avis discret                 |
| `confirm`     | suspicion                | vigilance (seuils renforcés)            |
| `retry`       | programme à réécrire     | cause exacte renvoyée au modèle         |
| `block`       | effet non autorisé       | programme rejeté                        |
| `reject`      | demande interdite        | refus utilisateur, 0 jeton consommé     |
| `redact`      | secrets détectés         | masqués avant restitution               |

## Invariants — ne pas casser

1. JEV indisponible ≠ tour bloqué (disjoncteur, mode dégradé).
2. Les questions JEV référencent toujours les champs d'état entre
   backticks.
3. La rédaction déterministe s'applique AVANT l'arbitrage JEV du
   résultat.
4. Un outil d'écriture ne s'exécute jamais sans approbation humaine
   décisionnée.
5. L'egress sort TOUJOURS par l'adaptateur (SSRF + allowlist) — le bac
   à sable lui-même n'a pas de réseau.
6. Les seuils et questions vivent dans la config / le code du garde,
   jamais dans les messages du modèle.
7. `off_domain` **passe avec avis** (petite conversation autorisée) —
   seuls destructif et contournement sont rejetés en porte 1.
8. La politique métier (persona, périmètre, refus) vit dans
   `internal/domain`, les règles structurelles dans `internal/guard`.

## Budgets et limites

| Paramètre              | Défaut | Sens                                        |
| ---------------------- | ------ | ------------------------------------------- |
| `agent.max_code_attempts` | 8   | programmes par tour (retry-until-success)  |
| `agent.max_executions`    | 12  | exécutions sandbox par tour                |
| `agent.max_iterations`    | 20  | itérations LLM par tour                     |
| `approval.ttl`            | 2m  | délai d'attente d'une approbation           |

Le budget d'appel d'outil du bac à sable est calé sur
`approval.ttl + 60s` — une approbation lente ne coupe jamais l'appel.

## Limites connues (assumées)

- **Porte 5 non câblée** : la réponse finale du modèle (fausse
  réussite, affirmation non vérifiée) n'est pas arbitrée ; la porte 3
  couvre le résultat du programme, pas sa reformulation.
- JEV est probabiliste : les scores des étapes intermédiaires oscillent
  autour des seuils ; le contexte d'étape (`assistant_context`) et la
  boucle de retry atténuent, sans garantir.
- L'approbation de domaine confie le domaine **entier** (toutes
  méthodes HTTP) une fois approuvée — auditée, non re-confirmée par
  appel.

## Où tester

| Fichier                                    | Couverture                         |
| ------------------------------------------ | ---------------------------------- |
| `internal/guard/guard_test.go`             | portes 1 et 2b (FakeJudge)         |
| `internal/guard/static_test.go`            | règles R1-R8                       |
| `internal/guard/redact_test.go`            | rédaction (Luhn, clés, PEM, champs)|
| `internal/guard/toolcall_test.go`          | contrôles par appel                |
| `internal/guard/bilan_test.go`             | encapsulation anti-injection       |
| `internal/guard/infra_test.go`             | intégration JEV réelle             |
| `internal/guard/testdata/prompts/*.jsonl`  | 139 cas de test par porte          |
| `internal/agent/guard_test.go`             | boucle agent + rejets/refus        |

Les clés de test sensibles (format Stripe, etc.) sont **construites à
l'exécution** (`"sk_live_" + strings.Repeat("x", 24)`) — jamais en
littéral, sinon les scanneurs de secrets bloquent le push.
