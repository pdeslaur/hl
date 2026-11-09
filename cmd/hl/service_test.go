package main

import "testing"

func TestLogsCommand(t *testing.T) {
	for _, tc := range []struct {
		name string
		sudo bool
		opts logsOptions
		want string
	}{{
		name: "recent",
		opts: logsOptions{lines: 100},
		want: `journalctl --no-pager -n 100 _UID="$(id -u 'gatus')"`,
	}, {
		name: "follow since, with sudo",
		sudo: true,
		opts: logsOptions{lines: 10, follow: true, since: "-1h"},
		want: `sudo -n journalctl --no-pager -n 10 -f --since '-1h' _UID="$(id -u 'gatus')"`,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			if got := logsCommand("gatus", tc.sudo, tc.opts); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}
