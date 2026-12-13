# Universal Importer for Immich

*[English](README.md)*

Une application Windows pour envoyer ses photos et vidéos vers un serveur
[Immich](https://immich.app), sans ligne de commande : Google Photos, iCloud,
Facebook et Messenger, Instagram, Picasa, de simples dossiers, ou un autre
serveur Immich.

![Universal Importer for Immich](docs/screenshot-dark-fr.png)

Elle s'appuie sur [immich-go](https://github.com/simulot/immich-go), l'outil
en ligne de commande de Simulot, qui fait l'essentiel du travail.
L'application lui donne une fenêtre, et ajoute ce qu'immich-go ne fait pas
seul : Facebook et Instagram, la liste des fichiers en erreur avec leur
raison, et la vérification de la clé API.

> Projet indépendant, sans lien avec Immich, FUTO ou immich-go.

## Installer

1. Télécharge le `.zip` de la dernière version dans *Releases*.
2. Décompresse-le où tu veux, puis lance `Universal-Importer-for-Immich.exe`.

Rien d'autre à installer. `immich-go.exe` est livré à côté et doit rester dans
le même dossier. Il n'est volontairement pas caché dans l'exe : un programme
qui en dépose un autre puis le lance passe pour un virus.

- **WebView2** : la fenêtre utilise Microsoft Edge WebView2, déjà présent dans
  Windows 11 et dans tout Windows 10 à jour. S'il manque, l'application ouvre
  la page de téléchargement de Microsoft.
- **SmartScreen** : l'exe n'est pas signé, donc Windows peut afficher
  « Windows a protégé votre ordinateur » au premier lancement. Clique sur
  *Informations complémentaires* puis *Exécuter quand même*.

## Utiliser

1. **Serveur Immich** : l'adresse de ton serveur et une clé API.
   « Ouvrir les clés API… » ouvre la page d'Immich où on la crée.
   « Tester la connexion » vérifie l'adresse, la clé et ses permissions.
   « Enregistrer… » garde un serveur sous un nom, pour passer de l'un à
   l'autre en un clic.
2. **Quoi envoyer** : choisis l'origine, puis ajoute les dossiers ou les
   `.zip`. Tu peux aussi les glisser dans la fenêtre.
3. **Options** : albums, tags, filtres, paires HEIC/JPEG ou RAW/JPEG… Passe
   la souris sur le petit ⓘ d'une option pour savoir ce qu'elle fait.
4. Coche **Simulation** pour un premier essai : tout est vérifié, rien n'est
   envoyé.
5. **Envoyer vers Immich**. L'ordinateur ne se met pas en veille pendant
   l'envoi, et la barre des tâches montre l'avancement.

Relancer un envoi ne crée pas de doublons : ce qui est déjà dans Immich est
sauté. On peut arrêter et reprendre quand on veut.

**À la fin**, un bilan montre ce qui a été envoyé, ce qui était déjà sur le
serveur et les erreurs. En cas d'erreur, la liste des fichiers concernés
s'ouvre toute seule, regroupés par raison et expliqués en clair : fichier
trop gros pour Cloudflare, serveur injoignable, fichier illisible… Un
bouton montre chaque fichier dans l'Explorateur.

## Les origines

| Origine | Ce qu'il faut ajouter |
|---|---|
| Dossier | Un ou plusieurs dossiers, ou des `.zip` |
| Google Photos | Tous les `takeout-*.zip` ensemble, ou leur dossier décompressé |
| iCloud | L'export de privacy.apple.com |
| Picasa | Un dossier avec ses `.picasa.ini` |
| Facebook + Messenger | Tous les `.zip` de l'export, en HTML ou en JSON |
| Instagram + messages | Le `.zip` de l'export, en HTML ou en JSON |
| Autre serveur Immich | Son adresse et une clé API : les photos sont copiées d'un serveur à l'autre |

### Facebook et Instagram

Ces exports retirent la date des photos : elle n'est plus que dans les pages
HTML ou les fichiers JSON qui les accompagnent. L'application les lit, puis
prépare une copie temporaire des photos et vidéos avec leur vraie date, leur
légende, leur position et leurs albums. immich-go envoie cette copie, qui est
supprimée après un envoi réussi. Prévois sur le disque `C:` à peu près la
taille des photos de l'export.

- Ajoute **tous** les `.zip` d'un export Facebook d'un coup : Facebook découpe
  les gros exports, et les photos d'un zip sont souvent décrites dans un autre.
- Les photos et vidéos des conversations (Messenger, messages privés
  d'Instagram) sont incluses, avec un album par conversation et
  « Envoyé par … » dans la description.
- Les GIF, autocollants, messages vocaux et pièces jointes sont laissés de
  côté.

## Confidentialité

- Tout se passe entre ton ordinateur et ton serveur Immich. Aucun autre
  service n'est contacté, sauf GitHub, au démarrage, pour lire le numéro de la
  dernière version. Ça se désactive dans l'onglet « Avancé ».
- Les clés API sont chiffrées avec ton compte Windows (DPAPI) dans
  `%AppData%\UniversalImporterForImmich\settings.json`. Elles sont passées à
  immich-go par variables d'environnement, jamais sur la ligne de commande.
- Les journaux sont dans `%LocalAppData%\UniversalImporterForImmich\logs`.

## Bon à savoir

- **Français / English** : le bouton en bas à gauche change la langue. Au
  premier lancement, elle suit celle de Windows.
- **Clé administrateur** : par défaut, les tâches d'Immich (miniatures,
  visages…) sont mises en pause pendant l'envoi, ce qui demande une clé
  d'administrateur. Si ta clé n'en est pas une, renseigne une clé admin, ou
  décoche l'option dans « Avancé ».
- **Arrêter** laisse immich-go finir proprement les fichiers en cours.
  « Forcer l'arrêt » coupe net ; l'application relance alors elle-même les
  tâches d'Immich mises en pause.

## immich-go livré avec l'application

Le `immich-go.exe` livré est la version **0.32.0**, construite depuis son code
source avec deux correctifs, déjà intégrés au projet mais pas encore publiés :

- [immich-go#1391](https://github.com/simulot/immich-go/pull/1391) : un
  fichier déjà présent sur le serveur pouvait être compté comme une erreur
  (`io: read/write on closed pipe`) et arrêter tout l'envoi ;
- [immich-go#1416](https://github.com/simulot/immich-go/pull/1416) : un
  fichier présent deux fois dans le même envoi faisait refuser par Immich tout
  un lot de l'album (`400 Bad Request`, `Invalid UUID`) : jusqu'à 50 photos
  restaient hors de leur album.

Les correctifs sont dans `immich-go-patches/`. Dès qu'une version officielle
les inclura, elle sera livrée telle quelle.

Pour utiliser un autre immich-go, remplace `immich-go.exe` à côté de
l'application : l'onglet « Avancé » indique lequel tourne.

## Construire

Depuis Linux, ou partout où il y a Go 1.26, sans CGO :

```bash
./build.sh                                  # immich-go 0.32.0 corrigé
IMMICH_GO_VERSION=v0.33.0 ./build.sh        # une version officielle, téléchargée et vérifiée
APP_VERSION=1.0.0 GITHUB_REPOSITORY=propriétaire/dépôt ./build.sh
```

Le script compile immich-go depuis son tag, vérifié par son commit, avec les
correctifs de `patches/`. Il lance ensuite les vérifications et les tests,
génère l'icône et le manifeste (`go-winres`), puis produit
`dist/Universal-Importer-for-Immich-win-x64/` et son `.zip`.

L'interface est une page HTML (`ui/index.html`, intégrée à l'exe) affichée par
[go-webview2](https://github.com/jchv/go-webview2).

## Licence

AGPL-3.0, comme immich-go (voir `LICENSE`). immich-go est l'œuvre de ses
auteurs ; son code source est sur <https://github.com/simulot/immich-go>.
