// The scene follows the sun where we live: night once it has set there (and the sky is dark), day
// again at dawn. The clock under the scene shows our time. ?time=day or ?time=night forces one,
// and so does clicking the lamp, for the rest of the visit. Tapping one of us plays their reaction
// once.

const scene = document.querySelector(".scene");
const clock = document.querySelector(".clock");
const { place, timeZone } = scene.dataset;
const lat = Number(scene.dataset.lat);
const lon = Number(scene.dataset.lon);
const lamp = scene.querySelector(".lamp-switch");
const forced = new URLSearchParams(location.search).get("time");
const time = new Intl.DateTimeFormat("en-US", { timeZone, weekday: "long", hour: "numeric", minute: "2-digit" });

// sunAltitude is the sun's height above the horizon in degrees, seen from lat, lon at date
// (the low-precision formulas from the Astronomical Almanac: good to a fraction of a degree).
function sunAltitude(date, lat, lon) {
  const rad = Math.PI / 180;
  const d = date.getTime() / 86400000 - 10957.5; // days since J2000.0
  const g = (357.529 + 0.98560028 * d) * rad; // mean anomaly
  const q = 280.459 + 0.98564736 * d; // mean longitude
  const ecliptic = (q + 1.915 * Math.sin(g) + 0.02 * Math.sin(2 * g)) * rad;
  const tilt = (23.439 - 0.00000036 * d) * rad;
  const ra = Math.atan2(Math.cos(tilt) * Math.sin(ecliptic), Math.cos(ecliptic));
  const dec = Math.asin(Math.sin(tilt) * Math.sin(ecliptic));
  const sidereal = (280.46061837 + 360.98564736629 * d) * rad;
  const hourAngle = sidereal + lon * rad - ra;
  return Math.asin(Math.sin(lat * rad) * Math.sin(dec) + Math.cos(lat * rad) * Math.cos(dec) * Math.cos(hourAngle)) / rad;
}

function update() {
  const now = new Date();
  // Civil twilight: it's night once the sun is 6 degrees below the horizon.
  const switched = sessionStorage.getItem("lamp");
  let night = sunAltitude(now, lat, lon) < -6;
  if (switched) night = switched === "on";
  else if (forced) night = forced === "night";
  document.documentElement.classList.toggle("night", night);
  lamp.setAttribute("aria-pressed", String(night));
  clock.textContent = `It's ${time.format(now)} in ${place}.`;
  clock.hidden = false;
}

update();
setInterval(update, 30000);

lamp.addEventListener("click", () => {
  const on = document.documentElement.classList.contains("night");
  sessionStorage.setItem("lamp", on ? "off" : "on");
  update();
});

for (const sprite of scene.querySelectorAll(".sprite")) {
  sprite.addEventListener("click", () => {
    if (sprite.classList.contains("reacting")) return;
    const seconds = parseFloat(getComputedStyle(sprite).getPropertyValue("--react-duration"));
    sprite.classList.add("reacting");
    setTimeout(() => sprite.classList.remove("reacting"), seconds * 1000);
  });
}
