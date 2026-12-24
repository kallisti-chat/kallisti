import { i18n, t } from "./i18n.svelte";

// The server's disk is nearly full (admins only, see textChannels).
export type DiskSpace = { free: number; reserve: number };

// 1024-based, like the upload limit. Rounded down, so it never claims more
// room than there is (by hand: older browsers ignore roundingMode).
const size = (bytes: number) => {
  const giga = bytes >= 1024 ** 3;
  const n = giga ? Math.floor((bytes / 1024 ** 3) * 100) / 100 : Math.floor(bytes / 1024 ** 2);
  const unit = giga ? "gigabyte" : "megabyte";
  const text = new Intl.NumberFormat(i18n.locale, { style: "unit", unit, maximumFractionDigits: 2, useGrouping: false }).format(n);
  return text.replace(" ", "\u00a0"); // no line break before the unit
};

export const diskWarning = ({ free, reserve }: DiskSpace) =>
  t(free <= reserve ? "client.diskStopped" : "client.diskLow", { free: size(free), reserve: size(reserve) });
