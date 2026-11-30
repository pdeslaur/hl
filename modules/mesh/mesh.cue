package mesh

// #Mesh is what every mesh shares: the service joins a private network of
// known devices, which reach it over HTTPS, with the mesh's certificate,
// proxied to port on localhost. A service's mesh field adds one key naming
// the mesh, such as tailscale.
#Mesh: {
	port: int & >0 & <65536
}
