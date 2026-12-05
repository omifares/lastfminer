import { initNavigation } from "./navigation.js";
import { initMixes } from "./mixes.js";
import { initDownloads } from "./downloads.js";
import { initLastFM } from "./lastfm.js";
import { initSpotify } from "./spotify.js";
import { initActivity } from "./activity.js";

document.addEventListener("DOMContentLoaded", () => {
  initNavigation();
  initMixes();
  initDownloads();
  initLastFM();
  initSpotify();
  initActivity();
});
