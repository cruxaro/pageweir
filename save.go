package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

type SaveRecord struct {
	Version int         `json:"version"`
	Target  string      `json:"target"`
	Stage   string      `json:"stage"`
	From    FileVersion `json:"from"`
	Size    int64       `json:"size"`
	Digest  string      `json:"sha256"`
}

var stagePattern = regexp.MustCompile(`^\.pageweir-[A-Z2-7]{20,64}\.stage$`)
var hashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func receiptName(name string) string {
	digest := sha256.Sum256([]byte(name))
	return fmt.Sprintf(".pageweir-%x.save", digest[:12])
}

func syncDir(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func lockDirectory(root *os.Root) (*os.File, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		dir.Close()
		return nil, fmt.Errorf("could not lock the save directory: %w", err)
	}
	return dir, nil
}

func current(root *os.Root, name string) (FileVersion, error) {
	f, v, err := openFile(root, name)
	if err != nil {
		return v, err
	}
	return v, f.Close()
}

func (b *Buffer) prepare() (SaveRecord, error) {
	var record SaveRecord
	if err := b.unchangedSource(); err != nil {
		return record, err
	}
	version, err := current(b.root, b.name)
	if err != nil || version != b.targetVersion {
		return record, errors.New("target changed externally; reopen it before saving")
	}
	journal := receiptName(b.name)
	if _, err := b.root.Lstat(journal); !errors.Is(err, fs.ErrNotExist) {
		return record, errors.New("a previous save requires recovery")
	}
	name := ".pageweir-" + rand.Text() + ".stage"
	file, err := b.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return record, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = b.root.Remove(name)
		}
	}()
	h := sha256.New()
	buffer := make([]byte, b.memory)
	stream := io.MultiWriter(h, file)
	err = func() error {
		for at := int64(0); at < b.size; {
			n, err := b.read(buffer[:min(int64(len(buffer)), b.size-at)], at)
			if err != nil {
				return err
			}
			if _, err := stream.Write(buffer[:n]); err != nil {
				return err
			}
			at += int64(n)
		}
		if err := b.unchangedSource(); err != nil {
			return err
		}
		return file.Sync()
	}()
	if err := errors.Join(err, file.Close()); err != nil {
		return record, err
	}
	record = SaveRecord{Version: 1, Target: b.name, Stage: name, From: version, Size: b.size, Digest: hex.EncodeToString(h.Sum(nil))}
	payload, err := json.Marshal(record)
	if err != nil {
		return record, err
	}
	tmp := ".pageweir-" + rand.Text() + ".receipt"
	receipt, err := b.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return record, err
	}
	defer b.root.Remove(tmp)
	_, err = receipt.Write(payload)
	if err == nil {
		err = receipt.Sync()
	}
	if err := errors.Join(err, receipt.Close()); err != nil {
		return record, err
	}
	if err := b.root.Link(tmp, journal); err != nil {
		return record, err
	}
	keep = true
	if err := syncDir(b.root); err != nil {
		return record, fmt.Errorf("prepared save retained: %w", err)
	}
	return record, nil
}

func loadRecord(root *os.Root, name string) (SaveRecord, error) {
	var result SaveRecord
	f, v, err := openFile(root, receiptName(name))
	if err != nil {
		return result, err
	}
	defer f.Close()
	if v.Size > 4096 {
		return result, errors.New("save record exceeds its size limit")
	}
	body, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(body) > 4096 {
		return result, errors.New("could not read the save record")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return result, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) || result.Version != 1 || result.Target != name ||
		!stagePattern.MatchString(result.Stage) || !hashPattern.MatchString(result.Digest) || result.Size < 0 ||
		result.Size > maxLength || result.From.Mode > 0o777 {
		return result, errors.New("invalid save record")
	}
	return result, nil
}

func checkBytes(file *os.File, v FileVersion, record SaveRecord, destination io.Writer, buffer []byte) error {
	if v.Size != record.Size {
		return errors.New("staged size does not match")
	}
	hash := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(hash, destination), io.LimitReader(file, record.Size+1), buffer)
	if err != nil {
		return err
	}
	if n != record.Size || hex.EncodeToString(hash.Sum(nil)) != record.Digest {
		return errors.New("staged bytes do not match their checksum")
	}
	info, err := file.Stat()
	if err != nil || fileVersion(info) != v {
		return errors.New("staged file changed during verification")
	}
	return nil
}

func finish(root *os.Root, r SaveRecord, buffer []byte) (FileVersion, error) {
	var empty FileVersion
	stage, stagedVersion, err := openFile(root, r.Stage)
	if errors.Is(err, fs.ErrNotExist) {
		target, version, err := openFile(root, r.Target)
		if err != nil {
			return empty, err
		}
		defer target.Close()
		if err := checkBytes(target, version, r, io.Discard, buffer); err != nil {
			return empty, fmt.Errorf("save retained: stage missing and target verification failed: %w", err)
		}
		return version, clearRecord(root, r.Target)
	}
	if err != nil {
		return empty, fmt.Errorf("save retained: %w", err)
	}
	defer stage.Close()
	if err := checkBytes(stage, stagedVersion, r, io.Discard, buffer); err != nil {
		return empty, fmt.Errorf("save retained: %w", err)
	}
	previous, err := current(root, r.Target)
	if err != nil || previous != r.From {
		return empty, errors.New("save retained: target changed; recover to a new path")
	}
	if err := stage.Chmod(fs.FileMode(r.From.Mode)); err != nil {
		return empty, err
	}
	if err := stage.Sync(); err != nil {
		return empty, err
	}
	previous, err = current(root, r.Target)
	if err != nil || previous != r.From {
		return empty, errors.New("save retained: target changed; recover to a new path")
	}
	here, err := root.Lstat(r.Stage)
	stagedVersion.Mode = r.From.Mode
	if err != nil || !here.Mode().IsRegular() || fileVersion(here) != stagedVersion {
		return empty, errors.New("save retained: stage changed before replacement")
	}
	if err := root.Rename(r.Stage, r.Target); err != nil {
		return empty, err
	}
	return stagedVersion, clearRecord(root, r.Target)
}

func clearRecord(root *os.Root, name string) error {
	if err := syncDir(root); err != nil {
		return fmt.Errorf("save was renamed; recovery record retained: %w", err)
	}
	if err := root.Remove(receiptName(name)); err != nil {
		return err
	}
	return syncDir(root)
}

func (b *Buffer) save() error {
	lock, err := lockDirectory(b.root)
	if err != nil {
		return err
	}
	defer lock.Close()
	record, err := b.prepare()
	if err != nil {
		return err
	}
	next, err := finish(b.root, record, make([]byte, b.memory))
	if err != nil {
		return err
	}
	b.targetVersion = next
	b.savedState = b.state
	return nil
}

func recoverSave(path, copyPath string, budget int) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(abs))
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := lockDirectory(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	r, err := loadRecord(root, filepath.Base(abs))
	if err != nil {
		return err
	}
	buffer := make([]byte, budget)
	if copyPath == "" {
		_, err := finish(root, r, buffer)
		return err
	}
	stage, stagedVersion, err := openFile(root, r.Stage)
	if err != nil {
		return err
	}
	defer stage.Close()
	destination, err := filepath.Abs(copyPath)
	if err != nil {
		return err
	}
	copyRoot, err := os.OpenRoot(filepath.Dir(destination))
	if err != nil {
		return err
	}
	defer copyRoot.Close()
	temp := ".pageweir-" + rand.Text() + ".copy"
	out, err := copyRoot.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer copyRoot.Remove(temp)
	err = checkBytes(stage, stagedVersion, r, out, buffer)
	if err == nil {
		err = out.Sync()
	}
	if err := errors.Join(err, out.Close()); err != nil {
		return err
	}
	if err := copyRoot.Link(temp, filepath.Base(destination)); err != nil {
		return err
	}
	if err := copyRoot.Remove(temp); err != nil {
		return err
	}
	return syncDir(copyRoot)
}
