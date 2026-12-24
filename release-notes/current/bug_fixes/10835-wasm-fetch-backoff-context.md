Fixed the Wasm HTTP fetcher sleeping through its retry backoff after the download's context was done; it now returns as soon as the context is canceled or times out.
