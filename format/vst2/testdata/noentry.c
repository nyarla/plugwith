/*
 * A shared library without the VSTPluginMain entry point. It is used to check
 * that the VST2 preflight and loader reject unrelated shared libraries without
 * aborting the process.
 */
int not_a_vst2_entry_point(void) {
	return 0;
}
