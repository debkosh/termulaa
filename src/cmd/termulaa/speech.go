package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Whisper on the Mac for session calls (docs/call.md): the phone records one
// utterance and posts it as a WAV to POST /api/transcribe; whisper.cpp turns
// it into text, prompted with his vocabulary (~/.termulaa/vocabulary.txt).

const (
	transcribeMax  = 8 << 20 // about four minutes of 16 kHz mono
	speechModel    = "ggml-large-v3-turbo-q8_0.bin"
	speechModelURL = "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/" + speechModel
	speechModelSum = "317eb69c11673c9de1e1f0d459b253999804ec71ac4c23c17ecf5fbe24e259a1"
	speechLanguage = "en"
	promptMax      = 600
)

// defaultVocabulary seeds vocabulary.txt: his project words and the Hindi he
// mixes in, so Whisper spells them as he means them.
var defaultVocabulary = []string{
	"termulaa", "memd", "project-b", "orchestrator", "keykosh", "synckosh", "amarit",
	"Claude", "Claude Code", "session", "tmux", "notify", "Gradle", "MR", "branch", "commit", "release",
	"haan", "nahi", "theek hai", "accha", "kal subah", "abhi", "bas",
}

func termulaaHome() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".termulaa")
}

func vocabularyPath() string { return filepath.Join(termulaaHome(), "vocabulary.txt") }
func speechModelPath() string {
	return filepath.Join(termulaaHome(), "models", speechModel)
}

// loadVocabulary reads one word or phrase per line ('#' starts a comment),
// writing the defaults first when the file is missing.
func loadVocabulary() []string {
	data, err := os.ReadFile(vocabularyPath())
	if errors.Is(err, os.ErrNotExist) {
		text := "# Words Whisper should know, one per line. Read on every transcription.\n" +
			strings.Join(defaultVocabulary, "\n") + "\n"
		os.MkdirAll(termulaaHome(), 0700)
		os.WriteFile(vocabularyPath(), []byte(text), 0600)
		return defaultVocabulary
	}
	var words []string
	for _, line := range strings.Split(string(data), "\n") {
		if w := strings.TrimSpace(line); w != "" && !strings.HasPrefix(w, "#") {
			words = append(words, w)
		}
	}
	return words
}

// whisperPrompt is the text Whisper reads as what came before: a sentence
// naming the words, cut to stay inside its prompt window.
func whisperPrompt(words []string) string {
	p := "Sudipta talks to his Claude Code sessions about"
	for i, w := range words {
		sep := ", "
		if i == 0 {
			sep = " "
		}
		if len(p)+len(sep)+len(w)+1 > promptMax {
			break
		}
		p += sep + w
	}
	return p + "."
}

func isWAV(b []byte) bool {
	return len(b) > 44 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WAVE"
}

// whisperCLI finds whisper.cpp's command: on PATH, else where brew and a
// source build put it (an amarit unit's PATH is short).
func whisperCLI() (string, error) {
	if p, err := exec.LookPath("whisper-cli"); err == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	for _, p := range []string{"/opt/homebrew/bin/whisper-cli", "/usr/local/bin/whisper-cli",
		filepath.Join(home, ".local", "bin", "whisper-cli")} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("whisper.cpp is not installed on this machine (brew install whisper-cpp)")
}

// errModelDownloading is returned while the model is still arriving.
type errModelDownloading struct{ percent int }

func (e errModelDownloading) Error() string {
	return fmt.Sprintf("the Mac is downloading its speech model, %d percent", e.percent)
}

var (
	modelMu       sync.Mutex
	modelFetching bool
	modelPercent  atomic.Int32
	whisperMu     sync.Mutex
)

// ensureSpeechModel answers nil when the model is there, else starts its
// download (once) and says how far it is.
func ensureSpeechModel() error {
	if _, err := os.Stat(speechModelPath()); err == nil {
		return nil
	}
	modelMu.Lock()
	defer modelMu.Unlock()
	if !modelFetching {
		modelFetching = true
		modelPercent.Store(0)
		go func() {
			err := downloadSpeechModel(io.Discard)
			if err != nil {
				fmt.Fprintln(os.Stderr, "termulaa: speech model:", err)
			}
			modelMu.Lock()
			modelFetching = false
			modelMu.Unlock()
		}()
	}
	return errModelDownloading{int(modelPercent.Load())}
}

// downloadSpeechModel fetches the model to models/, checks its sha256, and
// reports progress on w.
func downloadSpeechModel(w io.Writer) error {
	dst := speechModelPath()
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	resp, err := http.Get(speechModelURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: %s", resp.Status)
	}
	part := dst + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	defer os.Remove(part)
	sum := sha256.New()
	var got int64
	last := -1
	buf := make([]byte, 1<<20)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				return err
			}
			sum.Write(buf[:n])
			got += int64(n)
			if resp.ContentLength > 0 {
				pct := int(got * 100 / resp.ContentLength)
				modelPercent.Store(int32(pct))
				if pct != last {
					fmt.Fprintf(w, "\r%s: %d%%", speechModel, pct)
					last = pct
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr
		}
	}
	fmt.Fprintln(w)
	if err := f.Close(); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != speechModelSum {
		return errors.New("download: the model's checksum does not match")
	}
	return os.Rename(part, dst)
}

// transcribeWAV is the whisper.cpp call, a variable so tests can stub it.
var transcribeWAV = func(ctx context.Context, wav []byte, prompt string) (string, error) {
	cli, err := whisperCLI()
	if err != nil {
		return "", err
	}
	if err := ensureSpeechModel(); err != nil {
		return "", err
	}
	f, err := os.CreateTemp("", "termulaa-utterance-*.wav")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(wav); err != nil {
		f.Close()
		return "", err
	}
	f.Close()
	// One at a time: they share the GPU, and each is a fraction of a second.
	whisperMu.Lock()
	defer whisperMu.Unlock()
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, cli, "-m", speechModelPath(), "-f", f.Name(), "-l", speechLanguage,
		"--prompt", prompt, "-nt", "-np")
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("whisper.cpp failed: %v %s", err, strings.TrimSpace(lastLine(errOut.String())))
	}
	return strings.Join(strings.Fields(out.String()), " "), nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// handleTranscribe: POST /api/transcribe with a WAV body, answers {"text": "..."}.
// 503 while the model downloads, with the reason as the body; the phone says it.
func handleTranscribe(w http.ResponseWriter, r *http.Request) {
	wav, err := io.ReadAll(http.MaxBytesReader(w, r.Body, transcribeMax))
	if err != nil {
		http.Error(w, "the recording is too long", http.StatusRequestEntityTooLarge)
		return
	}
	if !isWAV(wav) {
		http.Error(w, "the body must be a WAV recording", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	text, err := transcribeWAV(ctx, wav, whisperPrompt(loadVocabulary()))
	if err != nil {
		var dl errModelDownloading
		if errors.As(err, &dl) {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"text": text})
}

// runSpeech is `termulaa speech setup|transcribe <file.wav>`.
func runSpeech(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "setup" && args[0] != "transcribe") || (args[0] == "transcribe" && len(args) != 2) {
		fmt.Fprint(stderr, helpFor("speech"))
		return exitUsage
	}
	cli, err := whisperCLI()
	if err != nil {
		fmt.Fprintln(stderr, "termulaa:", err)
		return exitTransport
	}
	words := loadVocabulary()
	if args[0] == "setup" {
		fmt.Fprintln(stdout, "whisper.cpp:", cli)
		fmt.Fprintf(stdout, "vocabulary: %s (%d words)\n", vocabularyPath(), len(words))
		if _, err := os.Stat(speechModelPath()); err != nil {
			if err := downloadSpeechModel(stdout); err != nil {
				fmt.Fprintln(stderr, "termulaa:", err)
				return exitTransport
			}
		}
		fmt.Fprintln(stdout, "model:", speechModelPath())
		return 0
	}
	wav, err := os.ReadFile(args[1])
	if err == nil && !isWAV(wav) {
		err = errors.New("not a WAV file")
	}
	if err != nil {
		fmt.Fprintln(stderr, "termulaa:", err)
		return exitUsage
	}
	if _, err := os.Stat(speechModelPath()); err != nil {
		fmt.Fprintln(stderr, "termulaa: no speech model yet; run `termulaa speech setup`")
		return exitTransport
	}
	start := time.Now()
	text, err := transcribeWAV(context.Background(), wav, whisperPrompt(words))
	if err != nil {
		fmt.Fprintln(stderr, "termulaa:", err)
		return exitTransport
	}
	fmt.Fprintln(stdout, text)
	fmt.Fprintf(stderr, "(%.2f s)\n", time.Since(start).Seconds())
	return 0
}
