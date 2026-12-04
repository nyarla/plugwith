// A shared library without any VST3 entry point. Preflight must reject it
// before dlopen is attempted.
extern "C" int pwvst3_test_not_a_plugin(void)
{
	return 42;
}
