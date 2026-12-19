package zip

import (
	"archive/zip"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"ld_shared/dto"
	"log/slog"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
)

// CompressFolderWithLevel 使用指定压缩级别压缩文件夹
func CompressFolderWithLevel(sourceDir string, targetFile string, level int) (err error) {
	return writeArchive(targetFile, level, func(zw *zip.Writer, buf []byte) error {
		return filepath.Walk(sourceDir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(sourceDir, path)
			if err != nil || rel == "." {
				return err
			}
			return addEntry(zw, buf, path, rel, info, nil)
		})
	})
}

// CompressFiles 直接从扫描清单读取文件；只生成文件条目，解压端按需创建父目录。
func CompressFiles(sourceDir, targetFile string, files []dto.CompareFileInfo, level int) error {
	return writeArchive(targetFile, level, func(zw *zip.Writer, buf []byte) error {
		for _, expected := range files {
			rel := expected.FileRelativePath
			if !filepath.IsLocal(rel) {
				return fmt.Errorf("无效的源文件路径: %s", rel)
			}
			path := filepath.Join(sourceDir, rel)
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if !matches(info, expected) {
				return fmt.Errorf("打包前源文件发生变化，请重试发布: %s", rel)
			}
			if err := addEntry(zw, buf, path, rel, info, &expected); err != nil {
				return err
			}
		}
		return nil
	})
}

func matches(info os.FileInfo, expected dto.CompareFileInfo) bool {
	return info.Mode().IsRegular() && info.Size() == expected.FileSize && info.ModTime().UnixNano() == expected.ModifyTimeNano
}

func writeArchive(targetFile string, level int, write func(*zip.Writer, []byte) error) (err error) {
	out, err := os.Create(targetFile)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	zw := zip.NewWriter(out)
	defer func() { err = errors.Join(err, zw.Close()) }()
	// 每个归档顺序写入，CreateHeader 会先关闭上一个条目的压缩器。
	var compressor *flate.Writer
	zw.RegisterCompressor(zip.Deflate, func(dst io.Writer) (io.WriteCloser, error) {
		if compressor == nil {
			w, err := flate.NewWriter(dst, level)
			if err != nil {
				return nil, err
			}
			compressor = w
		} else {
			compressor.Reset(dst)
		}
		return compressor, nil
	})
	return write(zw, make([]byte, 32*1024))
}

func addEntry(zw *zip.Writer, buf []byte, path, rel string, info os.FileInfo, expected *dto.CompareFileInfo) error {
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = strings.ReplaceAll(rel, `\`, "/")
	header.Method = zip.Deflate
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".zip", ".7z", ".gz", ".br", ".jpg", ".jpeg", ".png", ".webp", ".mp4", ".woff2":
		header.Method = zip.Store
	}
	if info.IsDir() {
		header.Name += "/"
		_, err = zw.CreateHeader(header)
		return err
	}
	if expected != nil {
		header.SetMode(0644)
	} // 保持原部署临时文件的权限
	writer, err := zw.CreateHeader(header)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	// 隐藏 os.File.WriteTo，确保每个文件复用同一块缓冲区。
	n, err := io.CopyBuffer(writer, struct{ io.Reader }{f}, buf)
	if err != nil || expected == nil {
		return err
	}
	after, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if n != expected.FileSize || !matches(after, *expected) || !os.SameFile(info, after) {
		return fmt.Errorf("打包期间源文件发生变化，请重试发布: %s", rel)
	}
	return nil
}

// UncompressZipReader 从io.ReaderAt解压zip文件到指定目录
func UncompressZipReader(reader io.ReaderAt, size int64, targetDir string) error {
	zipReader, err := zip.NewReader(reader, size)
	if err != nil {
		return err
	}

	// 确保目标目录存在
	if err := os.MkdirAll(targetDir, os.ModePerm); err != nil {
		return err
	}

	// 遍历压缩文件中的所有文件和目录
	for _, file := range zipReader.File {
		// 构建目标路径
		path := filepath.Join(targetDir, file.Name)

		// 如果是目录，创建它
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(path, file.Mode()); err != nil {
				return err
			}
			continue
		}

		// 确保父目录存在
		if err := os.MkdirAll(filepath.Dir(path), os.ModePerm); err != nil {
			return err
		}

		// 创建目标文件
		dstFile, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, file.Mode())
		if err != nil {
			return err
		}

		// 打开压缩文件
		srcFile, err := file.Open()
		if err != nil {
			dstFile.Close()
			return err
		}

		// 复制内容
		_, err = io.Copy(dstFile, srcFile)

		// 关闭文件
		srcFile.Close()
		dstFile.Close()

		if err != nil {
			return err
		}

		// 设置解压后文件的修改时间
		modTime := file.Modified
		slog.Debug("解压文件", "path", path, "modTime", modTime)
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			return err
		}
	}

	return nil
}

// UncompressZipFileHeader 解压zip文件到指定目录
func UncompressZipFileHeader(zipFile *multipart.FileHeader, targetDir string) error {
	file, err := zipFile.Open()
	if err != nil {
		return err
	}
	defer file.Close()

	return UncompressZipReader(file, zipFile.Size, targetDir)
}

func UncompressFolder(zipFile string, targetDir string) error {
	// 打开zip文件
	reader, err := zip.OpenReader(zipFile)
	if err != nil {
		return err
	}
	defer reader.Close()

	// 确保目标目录存在
	if err := os.MkdirAll(targetDir, os.ModePerm); err != nil {
		return err
	}

	// 遍历压缩文件中的所有文件和目录
	for _, file := range reader.File {
		// 构建目标路径
		path := filepath.Join(targetDir, file.Name)

		// 如果是目录，创建它
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(path, file.Mode()); err != nil {
				return err
			}
			continue
		}

		// 确保父目录存在
		if err := os.MkdirAll(filepath.Dir(path), os.ModePerm); err != nil {
			return err
		}

		// 创建目标文件
		dstFile, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, file.Mode())
		if err != nil {
			return err
		}

		// 打开压缩文件
		srcFile, err := file.Open()
		if err != nil {
			dstFile.Close()
			return err
		}

		// 复制内容
		_, err = io.Copy(dstFile, srcFile)

		// 关闭文件
		srcFile.Close()
		dstFile.Close()

		if err != nil {
			return err
		}

		// 设置解压后文件的修改时间
		modTime := file.Modified
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			return err
		}
	}

	return nil
}
