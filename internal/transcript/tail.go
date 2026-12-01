package transcript

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// ErrNotFound は会話ログのファイルが見つからないことを表す。
var ErrNotFound = errors.New("transcript not found")

// Find は projectsDir/*/<sessionID>.jsonl を探す。
func Find(projectsDir, sessionID string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(projectsDir, "*", sessionID+".jsonl"))
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "", ErrNotFound
	}
	return matches[0], nil
}

// Tail は会話ログを前回読んだ位置から続けて読む。
type Tail struct {
	Path string
	T    Transcript

	offset  int64
	partial []byte // 改行で終わっていない最後の断片
}

// Update は前回の位置から末尾まで読み、改行で終わった行だけを反映する。
func (tl *Tail) Update() error {
	f, err := os.Open(tl.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(tl.offset, io.SeekStart); err != nil {
		return err
	}
	// bufio.Scanner は 64 KB を超える行を読めないため、ReadBytes で読む。
	r := bufio.NewReaderSize(f, 64*1024)
	for {
		chunk, err := r.ReadBytes('\n')
		tl.offset += int64(len(chunk))
		if err == nil {
			line := chunk
			if len(tl.partial) > 0 {
				line = append(tl.partial, chunk...)
				tl.partial = nil
			}
			tl.T.Apply(line)
			continue
		}
		if err == io.EOF {
			tl.partial = append(tl.partial, chunk...)
			return nil
		}
		return err
	}
}
