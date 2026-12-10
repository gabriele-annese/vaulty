// Vaulty è una SPA pura: la maggior parte delle rotte richiede una sessione
// autenticata e/o il vault sbloccato (chiave privata decifrata in memoria),
// quindi non ha senso provare a pre-renderizzare o fare SSR di nulla — ogni
// pagina si costruisce lato client dopo aver interrogato l'API Go. Vale per
// tutto l'albero delle rotte (questo file è nel layout radice).
export const ssr = false;
