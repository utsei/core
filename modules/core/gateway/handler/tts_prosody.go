package handler

import (
	"math"
	"regexp"
	"strings"
	"unicode"
)

type ttsRequest struct {
	Text      string   `json:"text"`
	Emotion   string   `json:"emotion,omitempty"`
	Intensity *float64 `json:"intensity,omitempty"`
	Voice     string   `json:"voice,omitempty"`
	Speed     *float64 `json:"speed,omitempty"`
	Pitch     *float64 `json:"pitch,omitempty"`
	Volume    *float64 `json:"volume,omitempty"`
	Segmented bool     `json:"segmented,omitempty"`
}

type ttsParams struct {
	Text           string
	Emotion        string
	Voice          string
	Lang           string
	Speed          float64
	PitchSemitones float64
	VolumeDB       float64
}

type emotionProsody struct {
	speedMult      float64
	pitchSemitones float64
	volumeDB       float64
}

var emotionProsodyPresets = map[string]emotionProsody{
	"scared":    {speedMult: 0.91, pitchSemitones: 1.65, volumeDB: -2.8},
	"happy":     {speedMult: 1.10, pitchSemitones: 1.15, volumeDB: 0.9},
	"sad":       {speedMult: 0.88, pitchSemitones: -0.60, volumeDB: -2.0},
	"angry":     {speedMult: 1.06, pitchSemitones: -0.35, volumeDB: 1.5},
	"relaxed":   {speedMult: 0.92, pitchSemitones: -0.25, volumeDB: -0.8},
	"surprised": {speedMult: 1.10, pitchSemitones: 0.65, volumeDB: 0.8},
}

var emotionKeywords = map[string][]string{
	"scared": {"afraid", "scared", "frightened", "terrified", "fear", "scary", "nervous", "takut", "seram", "ngeri", "ketakutan", "cemas", "panik"},
	"sad": {"sedih", "maaf", "kecewa", "menangis", "nangis",
		"sad", "sorry", "apologize", "apologies", "unfortunately", "miss", "missed",
		"lonely", "hurt", "hurts", "heartbroken", "cry", "crying", "sigh", "tired",
		"exhausted", "regret", "loss", "lost", "pain", "grief", "depressed", "hopeless",
	},
	"happy": {"senang", "seneng", "bahagia", "gembira", "asyik", "hore", "yeay", "lega", "yayyy",
		"happy", "glad", "joy", "yay", "awesome", "great", "amazing", "wonderful",
		"fantastic", "love", "lovely", "excited", "exciting", "congrats", "congratulations",
		"thanks", "thank", "smile", "smiling", "laugh", "haha", "hehe", "brilliant",
	},
	"angry": {"marah", "kesal", "sebal",
		"angry", "mad", "furious", "annoyed", "annoying", "frustrated", "hate",
		"ridiculous", "unacceptable", "stop", "enough", "terrible", "awful", "worst",
	},
	"surprised": {"kaget", "terkejut",
		"whoa", "wow", "omg", "really", "seriously", "unbelievable", "shocked",
		"surprised", "surprise", "no way", "wait", "what",
	},
	"relaxed": {"santai", "tenang",
		"calm", "relax", "relaxed", "peaceful", "easy", "gentle", "quiet", "softly",
		"breathe", "sleep", "goodnight", "rest", "chill", "slowly",
	},
}

func resolveTTSParams(req ttsRequest, baseVoice, baseLang string, baseSpeed float64) ttsParams {
	return resolveTTSParamsWithOptions(req, baseVoice, baseLang, baseSpeed, true, 1.0)
}

func resolveTTSParamsWithOptions(req ttsRequest, baseVoice, baseLang string, baseSpeed float64, autoProsody bool, strength float64) ttsParams {
	if baseSpeed <= 0 {
		baseSpeed = defaultKokoroSpeed
	}
	strength = clampFloat(strength, 0.0, 1.5)

	emotion := ""
	intensity := 0.0
	if autoProsody && strength > 0 {
		explicit := strings.ToLower(strings.TrimSpace(req.Emotion))
		if explicit != "" && explicit != "neutral" {
			if _, ok := emotionProsodyPresets[explicit]; ok {
				emotion = explicit
				intensity = 1.0
				if req.Intensity != nil {
					intensity = clampFloat(*req.Intensity, 0.0, 1.0)
				}
			}
		} else if explicit == "" {
			emotion, intensity = inferEmotionFromText(req.Text)
		}
		intensity = clampFloat(intensity*strength, 0.0, 1.5)
	}

	preset := emotionProsodyPresets[emotion]
	speed := baseSpeed
	pitch := 0.0
	volume := 0.0
	if preset.speedMult > 0 {
		speed = baseSpeed * (1.0 + (preset.speedMult-1.0)*intensity)
		pitch = preset.pitchSemitones * intensity
		volume = preset.volumeDB * intensity
	}

	voice := strings.TrimSpace(req.Voice)
	lang := strings.TrimSpace(baseLang)
	if voice == "" {
		voice = strings.TrimSpace(baseVoice)
	} else {
		// Re-infer language from an explicitly overridden voice.
		lang = ""
	}
	if req.Speed != nil && *req.Speed > 0 {
		speed = *req.Speed
	}
	if req.Pitch != nil {
		pitch = *req.Pitch
	}
	if req.Volume != nil {
		volume = *req.Volume
	}

	return ttsParams{
		Text:           normalizeTTSText(req.Text),
		Emotion:        emotion,
		Voice:          voice,
		Lang:           lang,
		Speed:          clampFloat(speed, 0.5, 2.0),
		PitchSemitones: clampFloat(pitch, -4.0, 4.0),
		VolumeDB:       clampFloat(volume, -12.0, 6.0),
	}
}

func normalizeTTSText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip lightweight markdown markers so espeak-ng never reads symbols aloud.
	replacer := strings.NewReplacer(
		"**", "",
		"__", "",
		"`", "",
		" — ", ", ",
		"—", ", ",
		" – ", ", ",
		"–", ", ",
		" - ", ", ",
		"…", "...",
		"\r\n", "\n",
		"\r", "\n",
	)
	s = replacer.Replace(s)
	s = strings.ReplaceAll(s, "*", "")

	// Collapse excessive repeated punctuation while preserving natural pauses.
	for strings.Contains(s, "....") {
		s = strings.ReplaceAll(s, "....", "...")
	}
	for strings.Contains(s, "!!") {
		s = strings.ReplaceAll(s, "!!", "!")
	}
	for strings.Contains(s, "??") {
		s = strings.ReplaceAll(s, "??", "?")
	}

	// Normalize runs of whitespace and line breaks into crisp spacing.
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimSpace(s)
}

func splitTTSSegments(text string, maxSegments int) []string {
	var segments []string
	start := 0
	limit := -1
	if maxSegments > 1 {
		limit = maxSegments - 1
	}
	for _, boundary := range sentenceBoundary.FindAllStringIndex(text, limit) {
		if part := strings.TrimSpace(text[start:boundary[1]]); part != "" {
			segments = append(segments, part)
		}
		start = boundary[1]
	}
	if tail := strings.TrimSpace(text[start:]); tail != "" {
		segments = append(segments, tail)
	}
	if len(segments) == 0 {
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			return []string{trimmed}
		}
	}
	return segments
}

var moodCue = regexp.MustCompile(`(?i)\[(scared|happy|sad|angry|surprised|relaxed|neutral)\]`)
var clauseBreak = regexp.MustCompile(`(?i)[,;:…—]+\s*|\s+(?:but|tapi|namun)\s+`)

// A cue applies until the next cue or the end of the sentence.
// Split unmarked clauses only when both sides carry different moods.
func buildSegmentRequests(req ttsRequest, maxSegments int) []ttsRequest {
	var out []ttsRequest
	fallback := strings.ToLower(strings.TrimSpace(req.Emotion))
	if fallback == "fear" || fallback == "afraid" || fallback == "takut" {
		fallback = "scared"
	}
	emit := func(text, cue string) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		if maxSegments > 0 && len(out) >= maxSegments {
			out[len(out)-1].Text += " " + text
			return
		}
		part := req
		part.Text = text
		part.Segmented = false
		part.Emotion = fallback
		if cue != "" {
			part.Emotion = cue
		} else if fallback != "neutral" {
			if mood, amount := inferEmotionFromText(text); mood != "" {
				part.Emotion = mood
				if req.Intensity != nil {
					amount *= clampFloat(*req.Intensity, 0, 1)
				}
				part.Intensity = &amount
			} else if fallback == "" {
				part.Emotion = "neutral"
			}
		}
		out = append(out, part)
	}
	cue := ""
	for _, sentence := range splitTTSSegments(req.Text, 0) {
		start := 0
		for _, m := range moodCue.FindAllStringSubmatchIndex(sentence, -1) {
			emit(sentence[start:m[0]], cue)
			cue = strings.ToLower(sentence[m[2]:m[3]])
			start = m[1]
		}
		tail := sentence[start:]
		if cue == "" && fallback != "neutral" {
			start = 0
			for _, m := range clauseBreak.FindAllStringIndex(tail, -1) {
				cut := m[1]
				if strings.TrimSpace(tail[m[0]:m[0]+1]) == "" {
					cut = m[0]
				}
				left, _ := inferEmotionFromText(tail[start:cut])
				right, _ := inferEmotionFromText(tail[cut:])
				if left != "" && right != "" && left != right {
					emit(tail[start:cut], "")
					start = cut
				}
			}
			tail = tail[start:]
		}
		emit(tail, cue)
		if strings.TrimSpace(tail) != "" {
			cue = ""
		}
	}
	return out
}

func inferEmotionFromText(text string) (string, float64) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", 0
	}
	lower := strings.ToLower(trimmed)
	tokens := tokenizeWords(lower)
	tokenSet := make(map[string]int, len(tokens))
	for _, tok := range tokens {
		tokenSet[tok]++
	}

	scores := make(map[string]float64, len(emotionKeywords))
	for emotion, words := range emotionKeywords {
		for _, word := range words {
			if strings.Contains(word, " ") {
				if strings.Contains(lower, word) {
					scores[emotion] += 1.2
				}
				continue
			}
			if count := tokenSet[word]; count > 0 {
				scores[emotion] += float64(minInt(count, 2))
			}
		}
	}

	// Punctuation and cadence cues gently bias tone even without explicit mood words.
	hasEllipsis := strings.Contains(trimmed, "...") || strings.Contains(trimmed, "…")
	exclamations := strings.Count(trimmed, "!")
	hasSurprisePunct := strings.Contains(trimmed, "?!") || strings.Contains(trimmed, "!?")

	if hasEllipsis {
		if scores["relaxed"] > scores["sad"] {
			scores["relaxed"] += 0.6
		} else {
			scores["sad"] += 0.6
		}
	}
	if scores["scared"] > 0 {
		scores["scared"] += 0.5
	} else if hasSurprisePunct {
		scores["surprised"] += 1.2
	} else if exclamations > 0 {
		boost := math.Min(float64(exclamations)*0.45, 1.0)
		switch {
		case scores["angry"] > 0:
			scores["angry"] += boost
		case scores["surprised"] > scores["happy"]:
			scores["surprised"] += boost
		default:
			scores["happy"] += boost
		}
	}

	// Keep deterministic tie-breaking order.
	order := []string{"scared", "sad", "angry", "surprised", "happy", "relaxed"}
	bestEmotion := ""
	bestScore := 0.0
	for _, emotion := range order {
		if s := scores[emotion]; s > bestScore {
			bestScore = s
			bestEmotion = emotion
		}
	}
	if bestScore < 0.45 {
		return "", 0
	}
	intensity := clampFloat(0.35+bestScore*0.25, 0.45, 0.95)
	return bestEmotion, intensity
}

func tokenizeWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func edgeRateArg(speed float64) int {
	return int(math.Round((speed - 1.0) * 100.0))
}

func edgePitchHzArg(semitones float64) int {
	return int(math.Round(semitones * 7.0))
}

func edgeVolumePercentArg(db float64) int {
	if db == 0 {
		return 0
	}
	pct := int(math.Round((math.Pow(10.0, db/20.0) - 1.0) * 100.0))
	if pct < -50 {
		return -50
	}
	if pct > 50 {
		return 50
	}
	return pct
}

func clampFloat(v, minVal, maxVal float64) float64 {
	if math.IsNaN(v) {
		return minVal
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}
