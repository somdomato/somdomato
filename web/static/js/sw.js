// Service worker do app (/app). Servido em /sw.js com __VERSION__ trocado
// pela versão dos assets (ver httpserver/pwa.go).
//
// Faz só duas coisas: guarda os arquivos de /static/ e mostra uma tela
// própria quando o app abre sem internet. O áudio da rádio, o SSE (/events)
// e as buscas passam direto: nunca chamamos respondWith() para eles.
const VERSION = "__VERSION__";
const CACHE = `sdm-app-${VERSION}`;
const OFFLINE = "/app/offline";
const v = (path) => `${path}?v=${VERSION}`;

const PRECACHE = [
	OFFLINE,
	v("/static/css/output.css"),
	v("/static/images/logotipo.svg"),
	"/static/images/app/icon-192.png",
	"/static/fonts/nunito-400.woff2",
	"/static/fonts/nunito-700.woff2",
];

self.addEventListener("install", (event) => {
	event.waitUntil(
		caches
			.open(CACHE)
			.then((cache) => cache.addAll(PRECACHE))
			.then(() => self.skipWaiting()),
	);
});

self.addEventListener("activate", (event) => {
	event.waitUntil(
		caches
			.keys()
			.then((keys) => Promise.all(keys.filter((k) => k.startsWith("sdm-app-") && k !== CACHE).map((k) => caches.delete(k))))
			.then(() => self.clients.claim()),
	);
});

const fromCacheFirst = async (request) => {
	const cache = await caches.open(CACHE);
	const hit = await cache.match(request);
	if (hit) return hit;
	const res = await fetch(request);
	if (res.ok) cache.put(request, res.clone());
	return res;
};

self.addEventListener("fetch", (event) => {
	const { request } = event;
	if (request.method !== "GET") return;

	if (request.mode === "navigate") {
		event.respondWith(fetch(request).catch(async () => (await caches.match(OFFLINE)) || Response.error()));
		return;
	}

	const url = new URL(request.url);
	if (url.origin === self.location.origin && url.pathname.startsWith("/static/")) {
		event.respondWith(fromCacheFirst(request));
	}
});
