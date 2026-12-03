package design

// CN is cn, the registry's class merge, for the engine's tests to hold
// its class lists to. (Not a registry file: the fixture's own.)
func CN(classes ...string) string { return cn(classes...) }
