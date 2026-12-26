package engine

import "testing"

func TestBackupProtocols(t *testing.T) {
	onBoth(t, func(t *testing.T) {
		for _, c := range good {
			if !Full && !c.lite {
				continue
			}
			n, ok := parse(c.link)
			if !ok || !ValidBackupNode(n, "") {
				t.Errorf("failed to revalidate %s", c.name)
				continue
			}
			n.ID = "legacy:" + n.ID
			if !ValidBackupNode(n, "legacy") || ValidBackupNode(n, "other") {
				t.Errorf("wrong group handling for %s", c.name)
			}
			n.Port++
			if ValidBackupNode(n, "legacy") {
				t.Errorf("accepted altered endpoint for %s", c.name)
			}
		}
	})
}
