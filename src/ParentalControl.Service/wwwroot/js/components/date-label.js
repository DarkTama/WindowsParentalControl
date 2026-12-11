// Short date label shared by the schedule tab, its editor and the request card.
//
// dateLabel('2026-12-13') -> 'Sab, 13 Des' (id) or 'Sun, 13 Dec' (en), read as a local date.
// Input that is not yyyy-MM-dd is returned unchanged rather than shown as "Invalid Date".
import { getLang } from '/assets/js/i18n.js';

const ISO_DATE = /^(\d{4})-(\d{2})-(\d{2})$/;

export function dateLabel(iso) {
  const match = ISO_DATE.exec(String(iso ?? ''));
  if (!match) return String(iso ?? '');
  const date = new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]));
  return date.toLocaleDateString(getLang() === 'en' ? 'en-US' : 'id-ID',
    { weekday: 'short', day: 'numeric', month: 'short' });
}
