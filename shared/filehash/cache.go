package filehash

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

type entry struct {
	path string
	info os.FileInfo
	hash string
}

// Cache 按文件身份、大小和纳秒修改时间复用 SHA-256，使用 LRU 限制内存占用。
// 仅合并相同路径的在途计算，磁盘读取不占用 LRU 锁。
type Cache struct {
	mu       sync.Mutex
	pending  map[string]chan struct{}
	slots    chan struct{}
	capacity int
	entries  map[string]*list.Element
	recent   *list.List
	compute  func(string) (string, error)
}

func NewCache(capacity int) *Cache {
	if capacity < 1 {
		capacity = 1
	}
	return &Cache{
		pending: make(map[string]chan struct{}), slots: make(chan struct{}, 4), capacity: capacity,
		entries: make(map[string]*list.Element),
		recent:  list.New(),
		compute: hashFile,
	}
}

func (c *Cache) Hash(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	for {
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("不是普通文件: %s", path)
		}
		c.mu.Lock()
		if el := c.entries[path]; el != nil {
			cached := el.Value.(entry)
			if sameFileVersion(cached.info, info) {
				c.recent.MoveToFront(el)
				c.mu.Unlock()
				return cached.hash, nil
			}
			c.remove(path)
		}
		if done := c.pending[path]; done != nil {
			c.mu.Unlock()
			<-done
			continue
		}
		done := make(chan struct{})
		c.pending[path] = done
		c.mu.Unlock()
		c.slots <- struct{}{}
		hash, err := c.compute(path)
		<-c.slots
		if err == nil {
			var now os.FileInfo
			now, err = os.Stat(path)
			if err == nil && !sameFileVersion(info, now) {
				err = fmt.Errorf("计算哈希时文件发生变化，请重试发布: %s", path)
			}
		}
		c.mu.Lock()
		delete(c.pending, path)
		close(done)
		if err == nil {
			c.entries[path] = c.recent.PushFront(entry{path, info, hash})
			if c.recent.Len() > c.capacity {
				c.remove(c.recent.Back().Value.(entry).path)
			}
		}
		c.mu.Unlock()
		return hash, err
	}
}

// Parallel 以固定数量的工作协程按索引处理独立文件，保持结果顺序。
func Parallel(n int, run func(int) error) error {
	var wg sync.WaitGroup
	var once sync.Once
	var first error
	workers := min(n, 4)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := i; j < n; j += workers {
				if err := run(j); err != nil {
					once.Do(func() { first = err })
					return
				}
			}
		}()
	}
	wg.Wait()
	return first
}

func (c *Cache) remove(path string) {
	if element, ok := c.entries[path]; ok {
		c.recent.Remove(element)
		delete(c.entries, path)
	}
}

func sameFileVersion(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
