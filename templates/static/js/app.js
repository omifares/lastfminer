import { initNavigation } from "./navigation.js";
import { initMixes } from "./mixes.js";
import { initDownloads } from "./downloads.js";
import { initLastFM } from "./lastfm.js";
import { initSpotify } from "./spotify.js";
import { initActivity } from "./activity.js";

function init() {
  for (const initialize of [initNavigation, initDownloads, initLastFM, initMixes, initSpotify, initActivity]) {
    try {
      initialize();
    } catch (error) {
      console.error(`[UI] ${initialize.name}:`, error);
    }
  }
}

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", init, { once: true });
} else {
  init();
}
