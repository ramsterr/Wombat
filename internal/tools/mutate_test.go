package tools

import "testing"

func TestMayMutateIgnoresHarmlessRedirects(t *testing.T) {
	harmless := []string{
		"pwd; ls -la; which ffmpeg ffprobe python3 node convert magick 2>/dev/null; sw_vers",
		"python3 -c \"import PIL, numpy; print(PIL.__version__)\" 2>&1 | head -3",
		"ls -la",
		"echo hi",
		"git status",
		"grep -r foo . 2>/dev/null",
		"curl https://example.com",
		"yt-dlp --flat-playlist --print \"%(id)s\" \"ytsearch5:test\"",
		"ffmpeg -version",
		"pdflatex --version",
		"typst --version",
	}
	for _, cmd := range harmless {
		if MayMutate(cmd) {
			t.Errorf("MayMutate(%q) = true, want false", cmd)
		}
	}
	mutating := []string{
		"echo hi > out.txt",
		"echo hi >> out.txt",
		"cat a > b",
		"sed -i 's/a/b/' f.txt",
		"rm -rf build",
		"mkdir -p x",
		"cp a b",
		"curl -o out.png https://example.com/a.png",
		"wget -O out.png https://example.com/a.png",
		"yt-dlp https://example.com/video",
		"ffmpeg -i in.mp4 out.mp4",
		"pdflatex report.tex",
		"typst compile report.typ",
		"weasyprint in.html out.pdf",
		"pandoc -o out.pdf in.md",
		"python3 -c \"open('x','w').write('a')\"",
	}
	for _, cmd := range mutating {
		if !MayMutate(cmd) {
			t.Errorf("MayMutate(%q) = false, want true", cmd)
		}
	}
}

func TestNetworkWritesFileIsMutating(t *testing.T) {
	mutating := []string{
		"curl -o out.html https://example.com",
		"curl --output out.html https://example.com",
		"wget -O out.html https://example.com",
		"yt-dlp https://example.com/video",
		"ffmpeg -i in.mp4 out.mp4",
		"python3 -c \"open('x','w')\"",
	}
	for _, cmd := range mutating {
		if !MayMutate(cmd) {
			t.Errorf("%q should count as a mutation", cmd)
		}
	}
	safe := []string{
		"curl -s https://example.com",
		"curl -s https://example.com | head -20",
		"yt-dlp --flat-playlist https://example.com/video",
		"ffmpeg -version",
		"ls -la",
		"grep -r foo .",
	}
	for _, cmd := range safe {
		if MayMutate(cmd) {
			t.Errorf("%q should not count as a mutation", cmd)
		}
	}
}

func TestGitMutatingWithDirectory(t *testing.T) {
	blocked := []string{
		"git -C /tmp/other add .",
		"git --git-dir=/tmp/other/.git commit -m x",
		"git --work-tree=/tmp/other checkout .",
	}
	for _, cmd := range blocked {
		if !IsGitMutatingCommand(cmd) {
			t.Errorf("%q should count as a git mutation", cmd)
		}
	}
	if IsGitMutatingCommand("git -C /tmp/other status") {
		t.Error("read-only git command was treated as mutating")
	}
}
