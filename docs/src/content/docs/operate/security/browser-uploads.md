---
title: Browser uploads
description: How Kourou lets the web pages you list send upload chunks from a visitor's browser, without widening who may upload.
sidebar:
  order: 10
---

- A web page on another domain can send upload chunks only when you list its origin in `API_UPLOAD_ORIGINS`, since the services API answers no CORS (cross-origin resource sharing) header otherwise.
- Only the route that receives chunks answers a browser: every other route of the services API, and the devices API, stay closed to pages on other domains.
- The signed upload link stays the only thing that lets a chunk in, so listing an origin widens which pages can read the answers, never who may upload: a page still needs a link that a client with a key handed it.
- Each origin is matched exactly, echoed back rather than answered with `*`, and Kourou never allows credentials, so a listed page cannot ride on a visitor's cookies.
- The browser's preflight request needs no link and spends no chunk budget, but it passes the per-address limit like any request.
- Listing an origin means the visitors' browsers reach the chunk route, so that route leaves your private network, while the rest of the services API may stay behind it.
- A proxy in front of the services API passes the `Origin` header and `OPTIONS` requests through, and adds no CORS header of its own, so Kourou alone decides which pages are allowed.
- A `429` from the per-address limit carries no CORS header, so a browser sees a network error and the browser SDK retries it.

## Next steps

- [Configuration](/operate/guides/custom-deployment/configuration/#services-api) gives the origin format and the headers Kourou answers.
- [Run Kourou behind a proxy](/operate/guides/install/run-behind-a-proxy/) with the chunk route open to browsers.
