// @vitest-environment jsdom
import { flushSync, mount, unmount } from "svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import SettingsDialog from "../src/components/SettingsDialog.svelte";
import { t } from "../src/lib/i18n.svelte";
import { browserPushSupport, showsPush } from "../src/lib/push";
import { DEFAULT_SETTINGS } from "../src/lib/settings";
import { UA } from "./userAgents";

vi.mock("@tauri-apps/plugin-notification", () => ({ isPermissionGranted: async () => false, requestPermission: async () => "denied" }));
vi.mock("@tauri-apps/api/core", () => ({ invoke: async () => {} }));
vi.mock("@tauri-apps/api/event", () => ({ listen: async () => () => {} }));

// The notification settings per platform (a faked user agent and APIs).
type Device = { ua: string; touch?: number; app?: boolean; standalone?: boolean; notification?: boolean; push?: boolean };
const devices = {
  iosApp: { ua: UA.iphoneApp, touch: 5, app: true },
  ipadApp: { ua: UA.ipadApp, touch: 5, app: true },
  androidApp: { ua: UA.androidApp, touch: 5, app: true },
  macApp: { ua: UA.macApp, app: true },
  windowsApp: { ua: UA.windowsApp, app: true, notification: true, push: true },
  linuxApp: { ua: UA.linuxApp, app: true, notification: true },
  iosTab: { ua: UA.iphoneSafari, touch: 5 },
  iosHome: { ua: UA.iphoneSafari, touch: 5, standalone: true, notification: true, push: true },
  chromeAndroid: { ua: UA.chromeAndroid, touch: 5, notification: true, push: true },
  desktopBrowser: { ua: UA.chromeMac, notification: true, push: true },
} satisfies Record<string, Device>;

const mounted: ReturnType<typeof mount>[] = [];
const own = (key: string, value: unknown) => Object.defineProperty(navigator, key, { configurable: true, value });

const texts = (device: Device, temporary = false) => {
  own("userAgent", device.ua);
  own("maxTouchPoints", device.touch ?? 0);
  own("mediaDevices", { enumerateDevices: async () => [], addEventListener() {}, removeEventListener() {} });
  vi.stubEnv("DEV", false);
  vi.stubGlobal("matchMedia", () => ({ matches: device.standalone ?? false, addEventListener() {}, removeEventListener() {} }));
  if (device.app) vi.stubGlobal("__TAURI_INTERNALS__", {});
  if (device.notification) vi.stubGlobal("Notification", class { static permission = "default"; });
  if (device.push) {
    vi.stubGlobal("PushManager", class {});
    own("serviceWorker", { getRegistration: async () => undefined });
  }
  const shows = showsPush({ support: browserPushSupport(), account: { temporary }, added: false });
  const target = document.createElement("div");
  document.body.append(target);
  mounted.push(mount(SettingsDialog, { target, props: {
    settings: DEFAULT_SETTINGS, level: 0, start: "notifications", onChange() {}, onClose() {},
    push: shows ? { base: "", name: "ann", prefs: { quiet: [], loud: [], all: [], blocked: [] } } : undefined,
  } }));
  flushSync();
  const keys = [
    "settings.desktopNotifications", "settings.openNotifications", "settings.pushNotifications",
    "settings.pushInstallHint", "settings.pushIosAppHint", "settings.pushAndroidAppHint",
  ] as const;
  return keys.filter((k) => target.textContent!.includes(t(k))).map((k) => k.replace("settings.", ""));
};

beforeEach(() => {
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
});
afterEach(async () => {
  for (const component of mounted.splice(0)) await unmount(component);
  document.body.replaceChildren();
  for (const key of ["userAgent", "maxTouchPoints", "mediaDevices", "serviceWorker"]) Reflect.deleteProperty(navigator, key);
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

describe("notification settings", () => {
  it.each([
    ["iosApp", ["openNotifications", "pushIosAppHint"], ["openNotifications"]],
    ["ipadApp", ["openNotifications", "pushIosAppHint"], ["openNotifications"]],
    ["androidApp", ["openNotifications", "pushAndroidAppHint"], ["openNotifications"]],
    ["macApp", ["desktopNotifications"], ["desktopNotifications"]],
    ["windowsApp", ["desktopNotifications"], ["desktopNotifications"]],
    ["linuxApp", ["desktopNotifications"], ["desktopNotifications"]],
    ["iosTab", ["openNotifications", "pushInstallHint"], ["openNotifications"]],
    ["iosHome", ["openNotifications", "pushNotifications"], ["openNotifications"]],
    ["chromeAndroid", ["pushNotifications"], []],
    ["desktopBrowser", ["desktopNotifications", "pushNotifications"], ["desktopNotifications"]],
  ] as const)("%s: an account with a password, and a guest", (device, account, guest) => {
    expect(texts(devices[device])).toEqual(account);
    document.body.replaceChildren();
    expect(texts(devices[device], true)).toEqual(guest);
  });
});
