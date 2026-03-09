// This go.mod exists solely to exclude proxy/ from the parent claudebox module.
// These Go files are standalone patches copied into the wollomatic/socket-proxy
// Docker build context — they are NOT compiled as part of claudebox.
module claudebox-proxy-patches

go 1.26.0
