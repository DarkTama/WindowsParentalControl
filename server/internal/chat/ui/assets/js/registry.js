// Extension points for the layer on top (the family UI). The generic chat only
// knows kinds it can show itself: text and image.
//
//   registerKindRenderer(kind, fn)  fn(ctx) -> Node | null
//       ctx = { msg, mine, me, conv, members, store, api, t }
//   registerFrameHook(type, fn)     fn(frame, ctx) for any socket frame type,
//                                   including types the core does not know
//   registerRoute(name, fn)         '#/<name>' opens fn({ args, ctx })
//   registerSender(kind, fn)        outbox sender for a non-core kind (ask)
//   registerHeaderAction(fn)        fn(ctx) -> Node | null, shown in the list header
//   registerTab(spec)               a bottom tab: { id, label, icon, mount(root, k), default, routes,
//                                   show(), hide(), visible() }; label and icon may be functions
//   registerSettingsSection(fn)     fn(ctx) -> Node | null, added to the settings sheet
//   registerNameBadge(fn)           fn(person) -> string | null, a short label shown next to a
//                                   person's name (person = { personId, role, name })
const renderers = new Map();
const frameHooks = new Map();
const routes = new Map();
const senders = new Map();
const headerActions = [];

export function registerKindRenderer(kind, fn) {
  renderers.set(kind, fn);
}
export function kindRenderer(kind) {
  return renderers.get(kind) || null;
}

export function registerFrameHook(type, fn) {
  if (!frameHooks.has(type)) frameHooks.set(type, []);
  frameHooks.get(type).push(fn);
}
export function fireFrameHooks(type, frame, ctx) {
  for (const fn of frameHooks.get(type) || []) {
    try {
      fn(frame, ctx);
    } catch {
      /* a hook must not break the chat */
    }
  }
}

export function registerRoute(name, fn) {
  routes.set(name, fn);
}
export function routeHandler(name) {
  return routes.get(name) || null;
}

export function registerSender(kind, fn) {
  senders.set(kind, fn);
}
export function senderFor(kind) {
  return senders.get(kind) || null;
}

export function registerHeaderAction(fn) {
  headerActions.push(fn);
}
export function headerActionList() {
  return headerActions.slice();
}

const nameBadges = [];
export function registerNameBadge(fn) {
  nameBadges.push(fn);
}
// The first label a registered badge function gives for this person, or null.
export function nameBadge(person) {
  if (!person) return null;
  for (const fn of nameBadges) {
    try {
      const label = fn(person);
      if (label) return String(label);
    } catch {
      /* a badge function must not break the chat */
    }
  }
  return null;
}

const settingsSections = [];
export function registerSettingsSection(fn) {
  settingsSections.push(fn);
}
export function settingsSectionList() {
  return settingsSections.slice();
}

const tabSpecs = [];
export function registerTab(spec) {
  if (!spec || !spec.id || typeof spec.mount !== 'function') throw new Error('tab needs an id and mount()');
  const i = tabSpecs.findIndex((x) => x.id === spec.id);
  if (i >= 0) tabSpecs[i] = spec;
  else tabSpecs.push(spec);
}
export function tabList() {
  return tabSpecs.slice();
}
