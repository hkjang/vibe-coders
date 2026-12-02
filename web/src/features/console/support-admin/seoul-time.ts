// The publishing window of a notice is entered and shown in Asia/Seoul, the zone the
// gateway's quotas and reports use, whatever the administrator's own computer says.
// Korea has no daylight saving time, so the offset is a constant.

const offsetMinutes = 9 * 60;
const inputPattern = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})$/u;

/** RFC 3339 → value of an `<input type="datetime-local">`, read as Seoul time. */
export function toSeoulInput(value: string): string {
  if (!value) return "";
  const at = Date.parse(value);
  if (Number.isNaN(at)) return "";
  return new Date(at + offsetMinutes * 60_000).toISOString().slice(0, 16);
}

/** `datetime-local` value → RFC 3339 with the Seoul offset; "" when empty or malformed. */
export function fromSeoulInput(value: string): string {
  const match = inputPattern.exec(value.trim());
  if (!match) return "";
  const rfc = `${value.trim()}:00+09:00`;
  return Number.isNaN(Date.parse(rfc)) ? "" : rfc;
}

const seoulFormat = new Intl.DateTimeFormat("ko-KR", {
  timeZone: "Asia/Seoul",
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
});

export function formatSeoul(value: string): string {
  if (!value) return "";
  const at = Date.parse(value);
  return Number.isNaN(at) ? "" : seoulFormat.format(at);
}
