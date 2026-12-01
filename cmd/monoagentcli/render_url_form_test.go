package main

import "testing"

// The pages `crawl <url>` renders in the user's browser exclude this machine
// and its network under every spelling the browser reads as one.
func TestRenderURLRefusesLookAlikeLocalAddresses(t *testing.T) {
	for _, u := range []string{
		"http://\uff11\uff12\uff17.0.0.1/",
		"http://\uff11\uff12\uff17\uff0e\uff10\uff0e\uff10\uff0e\uff11/",
		"http://127\u30020\u30020\u30021/",
		"http://127.1/",
		"http://0x7f.0.0.1/",
		"http://printer.\uff4c\uff4f\uff43\uff41\uff4c/",
		"http://printer\u3002local/",
		"http://a.\uff4c\uff4f\uff43\uff41\uff4c\uff48\uff4f\uff53\uff54/",
		"http://db.\uff49\uff4e\uff54\uff45\uff52\uff4e\uff41\uff4c/",
		"http://\uff11\uff19\uff12\uff0e\uff11\uff16\uff18.1.1/",
		"http://[::ffff:127.0.0.1]/",
		"http://\uff4c\uff4f\uff43\uff41\uff4c\uff48\uff4f\uff53\uff54./",
	} {
		if err := checkRenderURL(u); err == nil {
			t.Errorf("%+q passed", u)
		}
	}
	for _, u := range []string{"https://example.com/a", "https://b\u00fccher.example/", "https://93.184.216.34/", "https://EXAMPLE.org./"} {
		if err := checkRenderURL(u); err != nil {
			t.Errorf("%+q refused: %v", u, err)
		}
	}
}
