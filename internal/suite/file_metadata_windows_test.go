package suite

import "testing"

func TestDescribeFileOnDifferentWindowsVolume(t *testing.T) {
	file := describeFile(`C:\project`, `D:\tests\criar.v2.httpgo`)
	if file.Name != "D:/tests/criar.v2.httpgo" || file.metadata.Filename != "criar.v2" || file.metadata.HasFilepath || file.metadata.Filepath != "" {
		t.Fatalf("different-volume file=%+v", file)
	}
}
