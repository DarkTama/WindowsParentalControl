// Placeholder brand, kept in one place for the chat app (decision 40).
// The working name is "Keluarga" and the icons are generated from icon.ico
// by tests/web/tools/make-icons.mjs. The manifest repeats the name because
// JSON cannot import this file; manifest.test.mjs fails if the two disagree.

export const BRAND = Object.freeze({
  appName: 'Keluarga',
  fullName: 'Parental Control Keluarga',
  iconBase: '/v/assets/chat/icons/',
  icon192: '/v/assets/chat/icons/icon-192.png',
  icon512: '/v/assets/chat/icons/icon-512.png',
  iconMaskable: '/v/assets/chat/icons/icon-maskable-512.png',
  themeColor: '#12141F', // --ink-950, the dark default
});
