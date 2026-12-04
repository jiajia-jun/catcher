package yuketang

import (
	"encoding/json"
	"fmt"
	"strings"
)

// 所有 id 与时间戳都用 json.Number 或 num 承接，避免经 float64 丢精度
// UserID、course_id、classroom_id 与 activity id 都是数字

type preInfoResp struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		QRContent string `json:"qrContent"`
		QRImage   string `json:"qrImage"`
		Token     string `json:"token"`
	} `json:"data"`
}

type pollResp struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		UserID json.Number `json:"UserID"`
		Auth   string      `json:"Auth"`
	} `json:"data"`
}

// errorResp 用于读取 400 时的业务 code
type errorResp struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

// 课程列表可能缺少 success 字段，指针用于区分「缺失」与「显式 false」
type courseListResp struct {
	Success *bool        `json:"success"`
	Op      string       `json:"op"`
	Msg     string       `json:"msg"`
	Data    []courseItem `json:"data"`
}

type courseItem struct {
	CourseID      json.Number `json:"course_id"`
	ClassroomID   json.Number `json:"classroom_id"`
	CourseName    string      `json:"course_name"`
	ClassroomName string      `json:"classroom_name"`
	UniversityID  json.Number `json:"university_id"`
	Role          int         `json:"role"`
}

type classroomLogsResp struct {
	Success *bool  `json:"success"`
	Msg     string `json:"msg"`
	Op      string `json:"op"`
	Data    struct {
		NowTime    num          `json:"now_time"`
		Activities [][]activity `json:"activities"`
	} `json:"data"`
}

// activity 的 ID / 时间也用 num；content 只有部分 type 才有
type activity struct {
	ID           num              `json:"id"`
	Type         int              `json:"type"`
	Title        string           `json:"title"`
	CreateTime   num              `json:"create_time"`
	CoursewareID num              `json:"courseware_id"`
	Content      *activityContent `json:"content"`
}

type activityContent struct {
	ScoreD num `json:"score_d"`
	LeafID num `json:"leaf_id"`
}

// courseDetailResp 只取章节树需要的 course_sign
type courseDetailResp struct {
	Op      string `json:"op"`
	Success *bool  `json:"success"`
	Msg     string `json:"msg"`
	Data    struct {
		CourseSign string `json:"course_sign"`
	} `json:"data"`
}

// chapterResp 是章节树，考试叶子带截止时间与跳转需要的 id
type chapterResp struct {
	Op      string `json:"op"`
	Success *bool  `json:"success"`
	Msg     string `json:"msg"`
	Data    struct {
		CourseChapter []chapterGroup `json:"course_chapter"`
	} `json:"data"`
}

type chapterGroup struct {
	ID              num           `json:"id"`
	Name            string        `json:"name"`
	SectionLeafList []chapterLeaf `json:"section_leaf_list"`
}

type chapterLeaf struct {
	ID            num    `json:"id"`
	ChapterID     num    `json:"chapter_id"`
	Name          string `json:"name"`
	LeafType      num    `json:"leaf_type"`
	ScoreDeadline num    `json:"score_deadline"`
	IsShow        bool   `json:"is_show"`
}

// num 承接作业列表里的数字字段
//
// 平台会把数字字段写成空字符串或带引号的数字，score_d 为 "" 时
// json.Number 会让整段响应解码失败，整门课的作业一起丢失
// 空值统一解成零值，交给逐条校验降级成 warning
type num string

func (n *num) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "null" {
		*n = ""
		return nil
	}
	if strings.HasPrefix(raw, `"`) {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		raw = strings.TrimSpace(s)
		if raw == "" {
			*n = ""
			return nil
		}
	}
	var check json.Number
	if err := json.Unmarshal([]byte(raw), &check); err != nil {
		return fmt.Errorf("数字字段不是合法数字: %q", raw)
	}
	*n = num(check.String())
	return nil
}

func (n num) String() string { return string(n) }
