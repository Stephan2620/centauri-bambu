package bridge

import (
	"bufio"
	"encoding/base64"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// job is what the bridge needs to know about a G-code file.
type job struct {
	printerModel string
	types        []string // per filament in the project
	colours      []string
	names        []string        // filament presets
	tools        []int           // filaments that are used, from 0
	picture      strings.Builder // base64
	inPicture    bool
}

var toolLine = regexp.MustCompile(`^T(\d{1,3})\s*(;.*)?$`)

// cleanGCode copies a file from Bambu Studio and leaves out lines that only Bambu's
// printers know: M639 (list of objects) and "M73 E" (filament change number).
func cleanGCode(dst io.Writer, src io.Reader) (*job, error) {
	j := &job{}
	in, out := bufio.NewReaderSize(src, 64<<10), bufio.NewWriterSize(dst, 64<<10)
	for {
		line, err := in.ReadString('\n')
		if err != nil && err != io.EOF {
			return j, err
		}
		if !strings.HasPrefix(line, "M639 ") && !strings.HasPrefix(line, "M73 E") {
			if _, err := out.WriteString(line); err != nil {
				return j, err
			}
		}
		j.read(strings.TrimRight(line, "\r\n"))
		if err == io.EOF {
			break
		}
	}
	slices.Sort(j.tools)
	return j, out.Flush()
}

// thumbnail returns the picture of the plate, or nil.
func (j *job) thumbnail() []byte {
	data, err := base64.StdEncoding.DecodeString(j.picture.String())
	if err != nil || len(data) == 0 {
		return nil
	}
	return data
}

func (j *job) read(line string) {
	switch {
	case strings.HasPrefix(line, "; thumbnail begin"):
		j.inPicture = j.picture.Len() == 0 // the first one is enough
	case strings.HasPrefix(line, "; thumbnail end"):
		j.inPicture = false
	case j.inPicture:
		if j.picture.Len() < 1<<20 {
			j.picture.WriteString(strings.TrimPrefix(line, "; "))
		}
	case strings.HasPrefix(line, "T"):
		if m := toolLine.FindStringSubmatch(line); m != nil {
			tool, _ := strconv.Atoi(m[1])
			j.use(tool)
		}
	case strings.HasPrefix(line, "; filament: "): // counted from 1
		for number := range strings.SplitSeq(line[len("; filament: "):], ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(number)); err == nil && n > 0 {
				j.use(n - 1)
			}
		}
	case strings.HasPrefix(line, "; "):
		key, value, ok := strings.Cut(line[2:], " = ")
		if !ok {
			return
		}
		switch key {
		case "printer_model":
			j.printerModel = value
		case "filament_type":
			j.types = splitList(value)
		case "filament_settings_id":
			j.names = splitList(value)
		case "filament_colour":
			j.colours = splitList(value)
		}
	}
}

func (j *job) use(tool int) {
	if !slices.Contains(j.tools, tool) {
		j.tools = append(j.tools, tool)
	}
}

func splitList(value string) []string {
	list := strings.Split(value, ";")
	for i := range list {
		list[i] = strings.Trim(list[i], `" `)
	}
	return list
}
