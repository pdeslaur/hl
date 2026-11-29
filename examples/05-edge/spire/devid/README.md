# DevIDs

`hl host devid <host>` writes each host's DevID here: `<host>.pem`, the certificate; `<host>.pub` and `<host>.priv`, the key's public area and its private part, encrypted to the host's TPM and useless anywhere else. `identity` reads them by host name. While a DevID is being replaced, `<host>.next.*` holds the new one, and the server accepts both agent IDs.

A host attesting with `x509pop` has none here.
