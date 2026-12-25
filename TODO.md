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

- [ ] **Let the portal sign in instance admins on older instances** (found
  2026-12-19)
  - Problem: an app lets the portal reissue an instance admin's login link only
    when the portal's service account there has `MadeByControl`
    (`made_by_control` in Python), which is set only when a control key created
    the instance (`ConnectPortalFromControl`, INST-26/INST-33). Instances
    connected with `portal-connect` or the Connect button answer 403
    `owner_required`, so an instance admin's tile cannot sign them in. The app
    still lists `instance_admin_sign_in`, so the portal does not see it coming.
  - Confirmed by Rook's `TestTheControlMadePortalReissuesInstanceAdminLinks`.
    That the instances below are affected is inferred from how their accounts
    were set up; no live tile has been tried. Try one first.
  - Fix: an owner-only, browser-session-only switch, off by default, "Let
    ProjectPortal sign in instance admins", beside "Sign me in from
    ProjectPortal" (`SetPortalSignsInOwner`, `server/routes/portal.go`). It
    allows only the login link: no role change, disable, revoke or delete.
    Use a flag of its own rather than setting `MadeByControl` from a route.
  - Order: webserver-spec, then both skills (go-webserver, python-webserver),
    then the apps through webserver-upgrade.
  - Also: have the app list the capability only when the calling service account
    can use it, so the portal's existing message in `openProject` shows.
  - Main, 14 apps where Claire's account "Admin" was promoted from user to
    instance admin on 2026-12-19: ImageUploadServer, Connections, TodoBoard,
    E2EEDB, QRCodeOrganizer, VocabTrainer, WorldFlags, Sudoku,
    BackroadRouteFinder, VideoToSlides, PDFTools, AIPhotoEdit, SharePointFiles,
    SemiTruckParkingTrainer (Rig Trainer). Until this is fixed, sign in there
    with a login link made on the app itself. E2EEDB does not list
    `instance_admin_sign_in` at all; find out why.
  - Family, 4 apps: Rook, Catan, MediaTracker, WSWO-History (next item).
  - After each app deploys, turn the switch on in the instance and open the
    tile to check it.
- [ ] **Finish "636 597" as instance admin in Family** (after the item above)
  - Done 2026-12-19: 26 Family apps, including the portal.
  - Rook: promote #9 "636 597" from user. #5 "636597" (no space) is an older
    plain admin; decide whether to keep it.
  - Catan: promote #4 from user.
  - MediaTracker: promote #15 from user (already renamed from "Admin").
  - WSWO-History: no account yet. Make one and link it to the same person in
    the Directory.
  - Promoting ends that account's sessions and voids its login link.
- [ ] **FlyoverNotifier 29 is not live.** The deploy stopped on 2026-12-19
  because `docker_url` in the live config changed from
  `http://127.0.0.1:24904` to the app's public address
  (`server.public_url`). 28 is still running. If the change is right, run
  `docker/run.sh --accept-docker-changes` in its EliteDesk worktree, then
  check that it is healthy on 29.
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

## Notes

Where the data is, so account cleanup does not lose it (checked 2026-12-19):
in Main, PRMA's library (2,637 papers) belongs to "Admin" (#4), and MRI
Experiment Designer's V4 to V11 belong to "Owner" (#1), with a second V11 under
"Admin" (#4). Do not delete any of these accounts.
