# TODO: app upgrades for the portal

Checked 2026-12-12 against each app's git state, `webserver-upgrade status`,
and the commits autodeploy runs on 7291HPEliteDesk.

## Done (checked 2026-12-12)

Everything from the 2026-11-22 to 11-28 lists is committed and deployed. The
EliteDesk runs each app's latest commit.

- Contract v2: MRIExperimentalDesignPlanner, AIS Counter, TodoBoard. All
  managed apps are now on contract v4.
- `admin-sessions`: ZoteroWebDAV, QRCodeOrganizer, MediaTracker,
  PaperReferenceManagerAddons, TodoBoard, MRIExperimentalDesignPlanner, Rook,
  ProjectPortal.
- Invite links: ZoteroWebDAV, PaperReference, PDFTools, Backroad Route Finder
  (template `invite_links`); Rook and VocabTrainer (adapter over their own
  join links).
- VideoToSlides is stamped and managed.
- QRCodeOrganizer's AI-feature work is committed, and it is managed.
- User-data copy (skills #77): in every managed app plus Rook and
  VocabTrainer, with each app's own records registered.
- ProjectPortal is on skills #80 (`6b19596`), committed as 46.
- Rook: rebuilt on the current template (Rook commit 79, 2026-12-11), on
  contract v4 and moved onto instances (Default and School), then given
  skills #80 (`view-link-options`) as commit 83 on 2026-12-12.
- Skills #80 (`view-link-options`) taken, pushed and deployed on 2026-12-12 in
  every other managed app: TodoBoard, E2EEDB, GetSetServer, ImageUploadServer,
  QRCodeOrganizer, ZoteroWebDAV, AIPhotoEdit, BackroadRouteFinder,
  MediaTracker, PDFTools, PaperReferenceManagerAddons, VideoToSlides,
  WSWO-History, and AIS Counter (from the M1). Existing view links lost their
  banner.
- SharePoint Files added to the Main group and to Control apps.
- Portal check, 2026-12-12: every app in Main (Check now), Family (21) and
  School (22) is up with a working key, on contract v4, except ZoteroWebDAV.

## Open

- [ ] **Account transfer** (webserver-spec AUTH-79..88, CROSS_PROJECT.md
  2026-12-14): spec done, skills next, then every app in MAP.yaml's `project_portal`
  section, then the portal's Directory menu item on app accounts.
- [ ] **iPB / IOSWebAppPushNotifications** (`~/WORKSPACE/PROJECTS/IOSWebAppPushNotifications`)
  - Still on contract v1, 49 skill commits behind (b286bc2), with 42 upgrades
    to choose from and 38 conflicts if all are taken.
  - Its API key code exists but is switched off in the live config
    (`auth.api_keys: false`), so the portal cannot reach it with a key.
    Switching it on is a config change you make yourself.
  - Decide between taking every upgrade and only what the portal needs
    before starting.
- [ ] **ZoteroWebDAV**: no live container on the EliteDesk, and its address
  (zotero-371c0a361.34353.org) no longer resolves, so the portal shows it
  down in Main. Find where it runs, or take it out of the catalog.
