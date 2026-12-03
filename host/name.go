package host

// DisplayName returns the name a plugin should be shown under. It falls back
// to the file name when the plugin does not report a name.
func DisplayName(pluginName, fileName string) string {
	if pluginName != "" {
		return pluginName
	}
	return fileName
}
