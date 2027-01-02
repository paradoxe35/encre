package ui

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/paradoxe35/encre/internal/config"
	"github.com/paradoxe35/encre/internal/history"
)

// Batches run only when a test calls them.
func newCard(t *testing.T) (*AnswerCard, fyne.App) {
	t.Helper()
	app := test.NewTempApp(t)
	// As in the app, where the settings window applies its theme before the card exists.
	app.Settings().SetTheme(newAppTheme(nil))
	card := NewAnswerCard(app)
	card.later = func(time.Duration, func()) {}
	card.animate = func(_, to fyne.Size, apply func(fyne.Size)) *fyne.Animation {
		apply(to)
		return nil
	}
	card.fade = func(_, to float64, apply func(float64), done func()) *fyne.Animation {
		apply(to)
		if done != nil {
			done()
		}
		return nil
	}
	return card, app
}

func answered(card *AnswerCard, question, answer string) {
	update, _, _ := card.Open(question, "", func() {})
	update(answer, true)
}

func TestAnswerCardShowsTheAnswerAndEscapeDismissesIt(t *testing.T) {
	card, _ := newCard(t)

	var shown, hidden int
	card.SetShowHideCallbacks(func() { shown++ }, func() { hidden++ })

	answered(card, "what is the capital of france", "**Paris**.")
	if !card.Visible() {
		t.Fatal("the card is not showing")
	}
	got := card.content.String()
	if !strings.HasPrefix(got, "what is the capital of france") || !strings.Contains(got, "Paris") {
		t.Fatalf("card reads %q", got)
	}

	answered(card, "and of spain", "Madrid.")
	if shown != 1 {
		t.Fatalf("show callback ran %d times for a card already up", shown)
	}

	card.window.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape})
	if card.Visible() || hidden != 1 {
		t.Fatalf("visible %v after escape, hide callback ran %d times", card.Visible(), hidden)
	}

	card.Hide()
	if hidden != 1 {
		t.Fatal("hiding a hidden card ran the callback again")
	}
}

func TestStreamedWordsAreBatchedAndTheLastOneShown(t *testing.T) {
	card, _ := newCard(t)
	var batch func()
	card.later = func(_ time.Duration, run func()) { batch = run }

	update, _, _ := card.Open("q", "", func() {})
	update("Paris", false)
	update("Paris is", false)
	if got := card.content.String(); strings.Contains(got, "Paris is") || batch == nil {
		t.Fatalf("rendered every word at once: %q", got)
	}

	batch()
	if got := card.content.String(); !strings.Contains(got, "Paris is") {
		t.Fatalf("a batched update never showed: %q", got)
	}

	update("Paris is the capital.", true)
	if got := card.content.String(); !strings.Contains(got, "the capital.") {
		t.Fatalf("the finished answer waited for the next batch: %q", got)
	}
}

func TestClosingAnAnswerBeingWrittenStopsIt(t *testing.T) {
	card, _ := newCard(t)

	stopped := 0
	update, _, _ := card.Open("q", "", func() { stopped++ })
	update("Paris", false)
	card.Hide()
	if stopped != 1 {
		t.Fatalf("stop ran %d times, want once", stopped)
	}

	update, _, _ = card.Open("q", "", func() { stopped++ })
	update("Paris.", true)
	card.Hide()
	if stopped != 1 {
		t.Fatal("closing a finished answer stopped it again")
	}
}

func TestHidingForCaptureKeepsTheAnswerRunningAndCanRestoreIt(t *testing.T) {
	card, _ := newCard(t)
	stopped := 0
	update, _, _ := card.Open("q", "", func() { stopped++ })
	session := card.session

	restore := card.HideForCapture()
	if restore == nil || !card.visible || card.mapped || card.session != session || stopped != 0 {
		t.Fatalf("capture hide changed answer state: visible=%t mapped=%t session=%d stopped=%d",
			card.visible, card.mapped, card.session, stopped)
	}

	card.rendered = time.Time{}
	update("answer while hidden", false)
	restore()
	if !card.visible || !card.mapped || card.session != session || stopped != 0 ||
		!strings.Contains(card.content.String(), "answer while hidden") {
		t.Fatalf("capture restore lost the active answer: visible=%t mapped=%t session=%d stopped=%d content=%q",
			card.visible, card.mapped, card.session, stopped, card.content.String())
	}
}

type focusRequestSpy struct {
	fyne.Window
	requests int
}

func (w *focusRequestSpy) RequestFocus() {
	w.requests++
}

func TestCaptureRestoreDoesNotForceWindowFocus(t *testing.T) {
	card, _ := newCard(t)
	answered(card, "q", "answer")
	card.window.Canvas().Unfocus()

	window := &focusRequestSpy{Window: card.window}
	card.window = window
	restore := card.HideForCapture()
	restore()

	if window.requests != 0 {
		t.Fatalf("capture restore requested focus %d times, want none", window.requests)
	}
}

func TestCaptureRestoreDoesNotReopenACardTheUserClosed(t *testing.T) {
	card, _ := newCard(t)
	stopped := 0
	card.Open("q", "", func() { stopped++ })
	restore := card.HideForCapture()

	card.Hide()
	restore()
	if card.visible || card.mapped || stopped != 1 {
		t.Fatalf("capture restore reopened a closed card: visible=%t mapped=%t stopped=%d",
			card.visible, card.mapped, stopped)
	}
}

func TestAnswerCardCopiesTheWholeAnswer(t *testing.T) {
	card, app := newCard(t)
	answered(card, "q", "line one\n\n- line two")

	test.Tap(card.copy)
	if got := app.Clipboard().Content(); got != "line one\n\n- line two" {
		t.Fatalf("clipboard holds %q", got)
	}
}

func TestALongQuestionDoesNotGrowTheFooter(t *testing.T) {
	card, _ := newCard(t)

	answered(card, "q", "a")
	footer := card.footer.MinSize().Height
	answered(card, strings.Repeat("a long spoken question ", 30), "a")

	if card.footer.MinSize().Height != footer {
		t.Fatal("the footer grew with the question")
	}
}

func TestLongAnswersStopGrowingTheCard(t *testing.T) {
	card, _ := newCard(t)

	answered(card, "q", "short")
	short := card.window.Canvas().Size().Height

	answered(card, "q", strings.Repeat("A long paragraph that keeps going. ", 200))
	long := card.window.Canvas().Size().Height

	if long <= short || long > answerMaxHeight {
		t.Fatalf("short %v, long %v, cap %v", short, long, answerMaxHeight)
	}
}

// No pointer move first: a two-finger scroll moves none.
func TestTheWheelScrollsAnAnswerThatOutgrewTheCard(t *testing.T) {
	settleScrolls(t)
	card, _ := newCard(t)
	var batch func()
	card.later = func(_ time.Duration, run func()) { batch = run }
	paragraph := "A long paragraph that keeps going. "

	update, _, _ := card.Open("q", "", func() {})
	update(strings.Repeat(paragraph, 200), false)
	batch()
	card.scroll.ScrollToTop()
	update(strings.Repeat(paragraph, 400), true)

	if laidOut, needed := card.content.Size().Height, card.content.MinSize().Height; laidOut < needed {
		t.Fatalf("the answer is laid out %v tall but needs %v, so the scroll sees nothing to scroll", laidOut, needed)
	}
	// Fyne aims the wheel at where it last saw the pointer, which may be anywhere on the card.
	wheel := card.window.Content().(*fyne.Container).Objects[0].(fyne.Scrollable)
	wheel.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.NewDelta(0, -100)})
	if card.scroll.Offset.Y <= 0 {
		t.Fatalf("the wheel left the answer at %v", card.scroll.Offset.Y)
	}
}

// streamInto runs Fyne's queued work on the test's goroutine, as the app does on its own thread:
// the test driver would run a scroll's fade timer on the timer's goroutine, racing the renders.
func streamInto(t *testing.T) (*AnswerCard, func(paragraphs int, done bool)) {
	t.Helper()
	card, app := newCard(t)
	var batch func()
	card.later = func(_ time.Duration, run func()) { batch = run }
	update, _, _ := card.Open("q", "", func() {})
	queue := queueFyneDo(t, app)
	return card, func(paragraphs int, done bool) {
		update(strings.Repeat("A long paragraph that keeps going. ", paragraphs), done)
		queue.drain()
		if !done {
			batch()
		}
	}
}

func TestAReaderKeepsTheirPlaceWhileTheAnswerGrows(t *testing.T) {
	settleScrolls(t)
	card, stream := streamInto(t)
	stream(100, false)
	stream(200, false)
	card.scroll.ScrollToTop()

	card.scroll.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.NewDelta(0, -120)})
	reading := card.scroll.Offset.Y
	stream(400, true)
	if card.scroll.Offset.Y != reading {
		t.Fatalf("the answer moved the reader from %v to %v", reading, card.scroll.Offset.Y)
	}
}

func TestScrollingWhileTheAnswerStreamsIsNeverUndone(t *testing.T) {
	settleScrolls(t)
	card, stream := streamInto(t)
	for paragraphs := 1; paragraphs <= 60; paragraphs++ {
		if paragraphs%5 == 0 {
			card.scroll.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.NewDelta(0, -40)})
		}
		reading := card.scroll.Offset.Y
		stream(paragraphs*8, paragraphs == 60)
		if card.scroll.Offset.Y != reading {
			t.Fatalf("after %d paragraphs the answer moved the reader from %v to %v", paragraphs*8, reading, card.scroll.Offset.Y)
		}
	}
	if card.scroll.Offset.Y == 0 {
		t.Fatal("the reader's scrolling never took")
	}
}

func TestALongAnswerStaysAtItsStartAsItGrows(t *testing.T) {
	card, stream := streamInto(t)
	stream(100, false)
	stream(200, false)
	stream(400, true)
	if card.scroll.Offset.Y != 0 {
		t.Fatalf("the answer moved to %v as it grew past the card", card.scroll.Offset.Y)
	}
}

// The card scrolls only once an answer outgrows its largest size, not by a fraction of a pixel before.
func TestAShortAnswerFitsWithoutScrolling(t *testing.T) {
	for _, answer := range []string{
		strings.Repeat("A short answer that wraps. ", 3),
		strings.Repeat("A short answer that wraps. ", 8),
		"Intro\n\n- one\n- two\n- three",
		"1. first item\n2. second item that is long enough to wrap onto a second line in the card",
	} {
		card, _ := newCard(t)
		update, _, _ := card.Open("q", "", func() {})
		update("Thinking", false)
		update(answer, true)
		if content, scroll := card.content.MinSize().Height, card.scroll.Size().Height; content > scroll {
			t.Errorf("%q is %v tall in a %v scroll", answer, content, scroll)
		}
	}
}

func TestPromptPutsTheKeyboardInTheInput(t *testing.T) {
	card, _ := newCard(t)

	card.Prompt()
	if !card.Visible() || card.window.Canvas().Focused() != card.input {
		t.Fatal("the input does not have the keyboard")
	}
	if card.content.String() != "" || card.copy.Visible() {
		t.Fatal("an empty card offers something to read or copy")
	}
}

func TestEnterSendsAndShiftEnterBreaksTheLine(t *testing.T) {
	card, _ := newCard(t)
	var asked []string
	card.SetOnAsk(func(question string) { asked = append(asked, question) })
	card.Prompt()

	test.Type(card.input, "first line")
	card.input.KeyDown(&fyne.KeyEvent{Name: desktop.KeyShiftLeft})
	card.input.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	card.input.KeyUp(&fyne.KeyEvent{Name: desktop.KeyShiftLeft})
	test.Type(card.input, "second")
	if len(asked) != 0 || card.input.Text != "first line\nsecond" {
		t.Fatalf("shift+enter sent or lost the line break: %q, %v", card.input.Text, asked)
	}

	card.input.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if len(asked) != 1 || asked[0] != "first line\nsecond" || card.input.Text != "" {
		t.Fatalf("enter did not send the question: %v, left %q", asked, card.input.Text)
	}

	card.input.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if len(asked) != 1 {
		t.Fatal("an empty input was sent")
	}
}

func TestShiftLetGoElsewhereDoesNotStickInTheInput(t *testing.T) {
	card, _ := newCard(t)
	var asked []string
	card.SetOnAsk(func(question string) { asked = append(asked, question) })
	card.Prompt()

	card.input.KeyDown(&fyne.KeyEvent{Name: desktop.KeyShiftLeft})
	card.input.FocusLost()
	card.input.FocusGained()
	test.Type(card.input, "hello")
	card.input.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if len(asked) != 1 || asked[0] != "hello" {
		t.Fatalf("enter after shift was let go elsewhere sent %v and left %q", asked, card.input.Text)
	}
}

func TestEscapeInTheInputClosesTheCard(t *testing.T) {
	card, _ := newCard(t)
	card.Prompt()

	card.input.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	if card.Visible() {
		t.Fatal("escape left the card open")
	}
}

func TestAQuestionWaitingShowsThatAnAnswerIsComing(t *testing.T) {
	card, _ := newCard(t)

	card.Open("capital of france?", "", func() {})
	if got := card.content.String(); !strings.Contains(got, "Thinking") {
		t.Fatalf("card reads %q", got)
	}
}

func TestAFailureShowsBelowWhatArrived(t *testing.T) {
	card, _ := newCard(t)

	update, fail, _ := card.Open("q", "", func() {})
	update("Paris is", false)
	fail("connection lost")
	got := card.content.String()
	if !strings.Contains(got, "Paris is") || !strings.Contains(got, "Connection lost") || strings.Contains(got, "Thinking") {
		t.Fatalf("card reads %q", got)
	}
}

func TestANewerQuestionIgnoresTheOlderAnswer(t *testing.T) {
	card, _ := newCard(t)

	stopped := false
	older, _, _ := card.Open("first", "", func() { stopped = true })
	newer, _, _ := card.Open("second", "", func() {})
	older("late words from the first answer", true)
	newer("Second answer.", true)

	got := card.content.String()
	if !stopped || strings.Contains(got, "late words") || !strings.Contains(got, "Second answer.") {
		t.Fatalf("stopped %v, card reads %q", stopped, got)
	}
}

func TestAnEmptyCardIsOnlyItsInput(t *testing.T) {
	card, _ := newCard(t)
	card.Prompt()
	empty := card.size.Height
	if card.reading.Visible() || empty < card.footer.MinSize().Height {
		t.Fatalf("an empty card of %v hides its input, or shows an empty scroll", empty)
	}

	if want := card.footer.MinSize().Height + 2*answerInset; empty != want {
		t.Fatalf("empty card is %v tall, want the input and equal space above and below: %v", empty, want)
	}

	answered(card, "q", "a")
	if empty >= card.size.Height {
		t.Fatalf("empty card %v tall, answered %v", empty, card.size.Height)
	}
}

func TestTheInputGrowsWithTheQuestionUpToALimit(t *testing.T) {
	card, _ := newCard(t)
	card.Prompt()
	one := card.footer.MinSize().Height

	card.input.SetText(strings.Repeat("a long question that wraps ", 4))
	two := card.footer.MinSize().Height
	card.input.SetText(strings.Repeat("a long question that wraps ", 40))
	most := card.footer.MinSize().Height

	if two <= one || most <= two || card.rows != maxInputRows {
		t.Fatalf("input heights %v, %v, %v with %d rows", one, two, most, card.rows)
	}
	card.input.SetText("")
	if card.footer.MinSize().Height != one {
		t.Fatal("the input did not shrink back once cleared")
	}
}

func TestRowsBreakBetweenWords(t *testing.T) {
	card, _ := newCard(t)
	card.Prompt()
	word := "abcdefgh"
	perLine := 0
	for line := word; card.input.rows(line) == 1; line += " " + word {
		perLine++
	}

	words := strings.TrimSpace(strings.Repeat(word+" ", perLine*2+1))
	if got := card.input.rows(words); got != 3 {
		t.Fatalf("%d words at %d a line took %d rows, want 3", perLine*2+1, perLine, got)
	}
	if got := card.input.rows("one\n\ntwo"); got != 3 {
		t.Fatalf("blank line counted as %d rows", got)
	}
}

func TestASpokenAnswerOffersTheInputForAFollowUp(t *testing.T) {
	card, _ := newCard(t)
	answered(card, "spoken question", "Answer.")

	if !card.input.Visible() || !card.send.Visible() {
		t.Fatal("a voice answer hides the input")
	}
	if !card.copy.Visible() {
		t.Fatal("a finished answer offers nothing to copy")
	}
}

func TestPromptAddsTheInputToAnAnswerForAFollowUp(t *testing.T) {
	card, _ := newCard(t)
	answered(card, "spoken question", "Answer.")

	card.Prompt()
	if !card.input.Visible() || card.window.Canvas().Focused() != card.input {
		t.Fatal("the follow-up input is not ready to type in")
	}
	if !strings.Contains(card.content.String(), "Answer.") {
		t.Fatal("asking a follow-up cleared the answer being read")
	}
}

func TestATypedQuestionKeepsTheInputForTheNext(t *testing.T) {
	card, _ := newCard(t)
	card.Prompt()
	answered(card, "typed question", "Answer.")

	if !card.input.Visible() {
		t.Fatal("the input went away after a typed question was answered")
	}
}

// Esc is released in the hide callback; the test window cannot send the WM's close intercept.
func TestEveryWayOfClosingRunsTheHideCallback(t *testing.T) {
	closers := map[string]func(*AnswerCard){
		"close button": func(c *AnswerCard) { test.Tap(closeButton(t, c)) },
		"escape":       func(c *AnswerCard) { c.window.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape}) },
		"escape in the input": func(c *AnswerCard) {
			c.input.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
		},
		"global escape": func(c *AnswerCard) { c.Hide() },
	}

	for name, close := range closers {
		card, _ := newCard(t)
		shown, hidden := 0, 0
		card.SetShowHideCallbacks(func() { shown++ }, func() { hidden++ })

		card.Prompt()
		close(card)
		if card.Visible() || shown != 1 || hidden != 1 {
			t.Errorf("%s: visible %v, show ran %d, hide ran %d", name, card.Visible(), shown, hidden)
		}
	}
}

func closeButton(t *testing.T, card *AnswerCard) *widget.Button {
	t.Helper()
	for _, object := range card.footer.(*fyne.Container).Objects {
		if actions, ok := object.(*fyne.Container); ok {
			return actions.Objects[len(actions.Objects)-1].(*widget.Button)
		}
	}
	t.Fatal("no close button in the footer")
	return nil
}

func TestLargerTextGrowsTheAnswerAndWidensTheCard(t *testing.T) {
	card, _ := newCard(t)
	answered(card, "q", strings.Repeat("A sentence to read. ", 12))
	before := card.size
	footer := card.footer.MinSize().Height

	card.SetTextSize(config.TextSizeLarger)
	if card.size.Width <= before.Width || card.size.Width > maxAnswerWidth {
		t.Fatalf("width %v after %v, cap %v", card.size.Width, before.Width, maxAnswerWidth)
	}
	if card.reading.Theme.Size(theme.SizeNameText) <= theme.DefaultTheme().Size(theme.SizeNameText) {
		t.Fatal("the answer text did not grow")
	}
	if card.footer.MinSize().Height != footer {
		t.Fatal("the input grew with the answer text")
	}

	card.SetTextSize(config.TextSizeSmall)
	if card.size.Width != answerWidth {
		t.Fatalf("small text widened the card to %v", card.size.Width)
	}
}

func TestASizeChangeGlidesWhileTheCardShows(t *testing.T) {
	card, _ := newCard(t)
	var glides []fyne.Size
	card.animate = func(from, to fyne.Size, apply func(fyne.Size)) *fyne.Animation {
		glides = append(glides, from, to)
		apply(to)
		return nil
	}

	answered(card, "q", "short")
	if len(glides) != 0 {
		t.Fatalf("the card glided open from nothing: %v", glides)
	}
	answered(card, "q", strings.Repeat("A longer answer that wraps. ", 10))
	if len(glides) != 2 || glides[1].Height <= glides[0].Height {
		t.Fatalf("growing did not glide from the old height to the new: %v", glides)
	}
}

func TestTheCardShrinksMoreSlowlyThanItGrows(t *testing.T) {
	small, large := fyne.NewSize(480, 140), fyne.NewSize(480, 440)
	grow, growCurve := glideFor(small, large)
	shrink, shrinkCurve := glideFor(large, small)
	if shrink <= grow {
		t.Fatalf("shrinking takes %v, growing %v", shrink, grow)
	}
	if reflect.ValueOf(shrinkCurve).Pointer() == reflect.ValueOf(growCurve).Pointer() {
		t.Fatal("shrinking eases out like growing, starting with a jump")
	}
}

func TestANewQuestionShrinksALongAnswersCardWithAGlide(t *testing.T) {
	card, _ := newCard(t)
	var glides []fyne.Size
	card.animate = func(from, to fyne.Size, apply func(fyne.Size)) *fyne.Animation {
		glides = append(glides, from, to)
		apply(to)
		return nil
	}
	answered(card, "q", strings.Repeat("A long answer that wraps over many lines. ", 60))
	tall := card.size.Height

	glides = nil
	card.Open("and shorter?", "", func() {})
	if len(glides) != 2 || glides[0].Height != tall || glides[1].Height >= tall {
		t.Fatalf("the card did not glide down from %v: %v", tall, glides)
	}
}

func TestTheClosedHookRunsOnceTheCardIsGone(t *testing.T) {
	card, _ := newCard(t)
	var finish func()
	card.fade = func(_, to float64, apply func(float64), done func()) *fyne.Animation {
		apply(to)
		if to == 0 {
			finish = done
		} else if done != nil {
			done()
		}
		return nil
	}
	closed := 0
	card.SetOnClosed(func() { closed++ })

	answered(card, "q", "a")
	card.Hide()
	if closed != 0 {
		t.Fatal("the hook ran while the card was still fading out")
	}
	finish()
	if closed != 1 {
		t.Fatalf("the hook ran %d times once the card was gone", closed)
	}

	answered(card, "q", "a")
	card.Hide()
	answered(card, "again", "a")
	finish()
	if closed != 1 {
		t.Fatal("the hook ran for a card reopened before its fade ended")
	}
}

func TestAStyleChangeWaitsForTheCardToClose(t *testing.T) {
	card, _ := newCard(t)
	answered(card, "Q", "A")
	shown := card.window

	if !designFor(card.style).glass {
		t.Fatal("a new card is not glass, the default")
	}

	card.SetStyle(config.CardStyleSolid)
	if card.window != shown {
		t.Fatal("the card was rebuilt while it showed")
	}
	if !designFor(card.style).glass {
		t.Fatal("the open card took on the new style before it was rebuilt")
	}

	card.Hide()
	answered(card, "Q", "A")
	if card.window == shown {
		t.Fatal("the card kept its old window after closing")
	}
	if designFor(card.style).glass {
		t.Fatal("the rebuilt card is still glass")
	}
}

func TestTheGlassCardFollowsTheAppVariant(t *testing.T) {
	card, app := newCard(t)
	variant := theme.VariantLight
	app.Settings().SetTheme(newAppTheme(&variant))

	card.SetStyle(config.CardStyleGlass)
	glass := card.cardTheme().Color(colorNameCard, theme.VariantDark)
	card.SetStyle(config.CardStyleSolid)
	solid := card.cardTheme().Color(colorNameCard, theme.VariantLight)

	if glass == solid {
		t.Fatal("the glass card took the solid card's dark colours in a light app")
	}
}

func TestNoLineOfAListRunsPastTheCard(t *testing.T) {
	card, _ := newCard(t)
	answered(card, "q", "Intro.\n\n"+
		"1. **Le paradoxe des jumeaux** : Selon la théorie de la relativité d'Einstein, un astronaute qui voyage à une vitesse proche de celle de la lumière vieillit moins vite qu'un jumeau resté sur Terre.\n"+
		"2. **Le paradoxe de Banach-Tarski** : Il suggère qu'on peut diviser une boule en un nombre fini de pièces et réassembler ces pièces pour former deux boules identiques à la première.\n\n"+
		"- un point qui ne tient pas sur une seule ligne de la carte, même quand elle est assez large pour en lire beaucoup")

	edge := card.content.Size().Width - card.readingTheme().Size(theme.SizeNameInnerPadding)
	texts := 0
	walkTexts(t, card.content, 0, func(text *canvas.Text, x float32) {
		texts++
		if end := x + text.MinSize().Width; end > edge+0.5 {
			t.Errorf("%q ends at %v, past the text's edge at %v", text.Text, end, edge)
		}
	})
	if texts == 0 {
		t.Fatal("found no text to measure")
	}
}

func walkTexts(t *testing.T, object fyne.CanvasObject, left float32, visit func(*canvas.Text, float32)) {
	t.Helper()
	if !object.Visible() {
		return
	}
	left += object.Position().X
	switch object := object.(type) {
	case *canvas.Text:
		visit(object, left)
	case *fyne.Container:
		for _, child := range object.Objects {
			walkTexts(t, child, left, visit)
		}
	case fyne.Widget:
		for _, child := range test.TempWidgetRenderer(t, object).Objects() {
			walkTexts(t, child, left, visit)
		}
	}
}

func TestListItemsTakeTheCardsTextSizeAndColours(t *testing.T) {
	card, app := newCard(t)
	variant := theme.VariantLight
	app.Settings().SetTheme(newAppTheme(&variant))
	card.SetTextSize(config.TextSizeLarger)
	answered(card, "Q", "Intro\n\n- first item\n- second item")

	reading := card.readingTheme()
	for _, text := range []string{"Intro", "first item", "• "} {
		segment := findText(card.content.Segments, text)
		if segment == nil {
			t.Fatalf("no text %q in the answer", text)
		}
		visual := segment.Visual().(*canvas.Text)
		if want := reading.Size(theme.SizeNameText); visual.TextSize != want {
			t.Fatalf("%q is %v points, want the card's %v", text, visual.TextSize, want)
		}
		if want := reading.Color(theme.ColorNameForeground, variant); visual.Color != want {
			t.Fatalf("%q is drawn in %v, want the dark card's %v", text, visual.Color, want)
		}
	}
}

func findText(segments []widget.RichTextSegment, text string) *widget.TextSegment {
	for _, segment := range segments {
		switch segment := segment.(type) {
		case *widget.TextSegment:
			if strings.HasPrefix(segment.Text, text) {
				return segment
			}
		case widget.RichTextBlock:
			if found := findText(segment.Segments(), text); found != nil {
				return found
			}
		case *cardList:
			for _, item := range segment.items {
				if item.marker != nil && strings.HasPrefix(item.marker.Text, text) {
					return item.marker
				}
				if found := findText(item.text.Segments, text); found != nil {
					return found
				}
			}
		}
	}
	return nil
}

func TestEveryCardStyleHasADesignAndAName(t *testing.T) {
	for _, style := range config.CardStyles {
		if _, ok := cardDesigns[style]; !ok {
			t.Errorf("style %q has no design", style)
		}
		if cardStyleLabels[style] == "" {
			t.Errorf("style %q has no name in settings", style)
		}
	}
}

func TestTablesTakeTheCardsTextSizeAndColours(t *testing.T) {
	card, app := newCard(t)
	variant := theme.VariantLight
	app.Settings().SetTheme(newAppTheme(&variant))
	card.SetTextSize(config.TextSizeLarger)
	answered(card, "Q", "| City | Country |\n| --- | --- |\n| Paris | France |")

	var table *cardTable
	for _, segment := range card.content.Segments {
		if found, ok := segment.(*cardTable); ok {
			table = found
		}
	}
	if table == nil {
		t.Fatal("the table was not drawn in the card's theme")
	}

	reading := card.readingTheme()
	texts := test.LaidOutObjects(table.Visual())
	var cells int
	for _, object := range texts {
		text, ok := object.(*canvas.Text)
		if !ok {
			continue
		}
		cells++
		if text.TextSize != reading.Size(theme.SizeNameText) {
			t.Errorf("%q is %v points, want the card's %v", text.Text, text.TextSize, reading.Size(theme.SizeNameText))
		}
		if want := reading.Color(theme.ColorNameForeground, variant); text.Color != want {
			t.Errorf("%q is drawn in %v, want the dark card's %v", text.Text, text.Color, want)
		}
	}
	if cells != 4 {
		t.Fatalf("drew %d cells, want the header and one row of two", cells)
	}
}

func TestAnUnknownTextSizeReadsAtTheDefaultSize(t *testing.T) {
	card, _ := newCard(t)
	card.SetTextSize("huge")
	if card.textScale != 1 {
		t.Fatalf("an unknown text size scales text by %v", card.textScale)
	}
}

func TestAMessageIsCapitalisedAndAnEmptyOneStaysEmpty(t *testing.T) {
	if got := sentence("the API key was refused"); got != "The API key was refused" {
		t.Errorf("got %q", got)
	}
	for _, kept := range []string{"", "ctrl+alt+space: already in use", "macOS refused it", "openai: rate limited"} {
		if got := sentence(kept); got != kept {
			t.Errorf("%q became %q", kept, got)
		}
	}
}

func TestATableKeepsItsAlignmentLinksAndEmptyRows(t *testing.T) {
	card, _ := newCard(t)
	answered(card, "Q", "| Item | Price |\n| --- | ---: |\n| [Docs](https://example.com) | 4 |\n|  |  |")

	var table *cardTable
	for _, segment := range card.content.Segments {
		if found, ok := segment.(*cardTable); ok {
			table = found
		}
	}
	if table == nil {
		t.Fatal("no table in the answer")
	}
	if table.align(1) != fyne.TextAlignTrailing {
		t.Fatalf("the price column aligns %v, want trailing", table.align(1))
	}

	objects := test.LaidOutObjects(table.Visual())
	var link bool
	for _, object := range objects {
		if _, ok := object.(*widget.Hyperlink); ok {
			link = true
		}
	}
	if !link {
		t.Error("the link in a cell lost its hyperlink")
	}

	grid := table.Visual().(*sideScroll).Content.(*fyne.Container)
	layout := grid.Layout.(*tableLayout)
	_, heights := layout.measure(grid.Objects)
	if empty := heights[len(heights)-1]; empty < heights[0] {
		t.Errorf("an empty row is %v high, want as tall as the header (%v)", empty, heights[0])
	}
}

func TestTheCardShowsWhatIsLookedUpUntilTheAnswerStarts(t *testing.T) {
	card, _ := newCard(t)
	update, _, status := card.Open("Weather in Paris?", "", func() {})

	status("Checking the weather in Paris\nLooking up “Paris” on Wikipedia")
	got := card.content.String()
	for _, line := range []string{"Checking the weather in Paris…", "Looking up “Paris” on Wikipedia…"} {
		if !strings.Contains(got, line) {
			t.Errorf("the card lacks %q:\n%s", line, got)
		}
	}
	if strings.Contains(got, "Thinking") {
		t.Error("the card says it is thinking while it looks things up")
	}

	update("Sunny, 21°C.", true)
	if got := card.content.String(); strings.Contains(got, "Checking the weather") || !strings.Contains(got, "Sunny") {
		t.Fatalf("after the answer the card reads %q", got)
	}
}

func TestTheLookupLinesGoWhenTheAnswerEndsWithoutText(t *testing.T) {
	card, _ := newCard(t)
	update, _, status := card.Open("q", "", func() {})
	status("Searching the web for “go”")
	update("", true)
	if got := card.content.String(); strings.Contains(got, "Searching") {
		t.Fatalf("a finished card still reads %q", got)
	}

	_, fail, status := card.Open("q", "", func() {})
	status("Searching the web for “go”")
	fail("the service is having trouble")
	if got := card.content.String(); strings.Contains(got, "Searching") || !strings.Contains(got, "The service is having trouble") {
		t.Fatalf("a failed card reads %q", got)
	}
}

func TestTheInputIsReadyOnceAnAnswerIsIn(t *testing.T) {
	card, _ := newCard(t)
	update, _, _ := card.Open("spoken question", "", func() {})
	update("Half an ans", false)
	if card.window.Canvas().Focused() == card.input {
		t.Fatal("the input took the focus before the answer was in")
	}
	update("Half an answer.", true)
	if card.window.Canvas().Focused() != card.input {
		t.Fatal("a finished answer leaves the input without the cursor")
	}

	card.window.Canvas().Unfocus()
	_, fail, _ := card.Open("another", "", func() {})
	fail("the service is having trouble")
	if card.window.Canvas().Focused() != card.input {
		t.Fatal("a failed answer leaves the input without the cursor")
	}
}

func withAsked(card *AnswerCard, pairs ...string) {
	var asked []history.Entry
	for i := 0; i < len(pairs); i += 2 {
		asked = append(asked, history.Entry{ID: pairs[i], Original: pairs[i], Result: pairs[i+1]})
	}
	card.SetHistory(func() []history.Entry { return asked })
}

func press(card *AnswerCard, key fyne.KeyName) {
	card.input.TypedKey(&fyne.KeyEvent{Name: key})
}

func TestUpGoesBackThroughWhatWasAskedAndDownComesBackToAFreshCard(t *testing.T) {
	card, _ := newCard(t)
	withAsked(card, "newest", "c", "middle", "b", "oldest", "a")
	card.Prompt()

	for _, step := range []struct {
		key       fyne.KeyName
		following string
	}{
		{fyne.KeyUp, "newest"}, {fyne.KeyUp, "middle"}, {fyne.KeyUp, "oldest"}, {fyne.KeyUp, "oldest"},
		{fyne.KeyDown, "middle"}, {fyne.KeyDown, "newest"}, {fyne.KeyDown, ""}, {fyne.KeyDown, ""},
	} {
		press(card, step.key)
		if got := card.Following(); got != step.following {
			t.Fatalf("after %s the card follows %q, want %q", step.key, got, step.following)
		}
		if shown := card.content.String(); step.following != "" && !strings.HasPrefix(shown, step.following) {
			t.Fatalf("after %s the card reads %q", step.key, shown)
		}
	}
	if card.content.String() != "" || card.reading.Visible() {
		t.Fatalf("past the newest the card still reads %q", card.content.String())
	}
}

func TestTheArrowsMoveThroughAQuestionBeingWritten(t *testing.T) {
	card, _ := newCard(t)
	withAsked(card, "earlier", "a")
	card.Prompt()

	test.Type(card.input, "half a question")
	press(card, fyne.KeyUp)
	if card.Following() != "earlier" || card.content.String() != "" {
		t.Fatalf("up browsed away from a question being written: following %q", card.Following())
	}
}

func TestTheArrowsWaitForTheAnswer(t *testing.T) {
	card, _ := newCard(t)
	withAsked(card, "earlier", "a")
	card.Open("still answering", "now", func() {})

	press(card, fyne.KeyUp)
	if !strings.HasPrefix(card.content.String(), "still answering") {
		t.Fatalf("up replaced an answer still coming: %q", card.content.String())
	}
}

func TestTheNextQuestionFollowsTheAnswerJustGiven(t *testing.T) {
	card, _ := newCard(t)
	update, _, _ := card.Open("q", "just-asked", func() {})
	update("a", true)
	if card.Following() != "just-asked" {
		t.Fatalf("following %q", card.Following())
	}

	withAsked(card, "just-asked", "a", "before", "b")
	press(card, fyne.KeyUp)
	if card.Following() != "before" {
		t.Fatalf("up from the answer just given went to %q, want the one before it", card.Following())
	}
}

func TestAFailedQuestionLeavesTheThreadWhereItWas(t *testing.T) {
	card, _ := newCard(t)
	withAsked(card, "earlier", "a")
	card.Prompt()
	press(card, fyne.KeyUp)

	_, fail, _ := card.Open("q", "failed", func() {})
	fail("no provider")
	if card.Following() != "earlier" {
		t.Fatalf("after a failure the card follows %q", card.Following())
	}
}

func TestAReopenedCardResumesTheLatestSavedThread(t *testing.T) {
	card, _ := newCard(t)
	withAsked(card, "asked", "answer")
	if card.Following() != "asked" {
		t.Fatalf("a card with saved history follows %q, want the latest exchange", card.Following())
	}
	update, _, _ := card.Open("q", "asked", func() {})
	update("a", true)

	card.Hide()
	if card.Following() != "asked" {
		t.Fatalf("a closed card follows %q, want the latest saved exchange", card.Following())
	}
	card.Prompt()
	if card.Following() != "asked" || card.content.String() != "" {
		t.Fatalf("the reopened card follows %q and reads %q, want saved context and a blank prompt",
			card.Following(), card.content.String())
	}
}

func TestTheCardNeverGlidesBelowWhatItsContentNeeds(t *testing.T) {
	card, _ := newCard(t)
	card.Prompt()
	card.animate = func(from, _ fyne.Size, apply func(fyne.Size)) *fyne.Animation {
		apply(fyne.NewSize(from.Width, from.Height+1))
		return nil
	}

	answered(card, "q", "a")
	if least := card.window.Content().MinSize().Height; card.size.Height < least {
		t.Fatalf("the card glided to %v, below the %v its content needs", card.size.Height, least)
	}
}

func TestALongQuestionLeavesTheAnswerInView(t *testing.T) {
	card, _ := newCard(t)
	question := strings.Repeat("Please read this carefully and tell me what you think. ", 80)

	update, fail, _ := card.Open(question, "", func() {})
	update("Short answer.", true)
	shown := card.content.Segments[0].(*widget.TextSegment).Text
	if strings.Count(shown, "\n") >= questionLines || !strings.HasSuffix(shown, "…") || card.size.Height >= answerMaxHeight {
		t.Fatalf("the question shows as %q in a card %v tall", shown, card.size.Height)
	}

	_, fail, _ = card.Open(question, "", func() {})
	fail("your question is 4400 characters, over the 1000 limit")
	if card.size.Height >= answerMaxHeight || !strings.Contains(card.content.String(), "over the 1000 limit") {
		t.Fatalf("the failure is pushed out of a card %v tall", card.size.Height)
	}
}

func TestAWordTooLongForTheInputGrowsIt(t *testing.T) {
	card, _ := newCard(t)
	card.Prompt()
	card.input.SetText(strings.Repeat("Supercalifragilistic", 12))
	if card.rows != maxInputRows {
		t.Fatalf("an endless word shows in %d rows, want %d", card.rows, maxInputRows)
	}
}

func links(segments []widget.RichTextSegment) map[string]string {
	found := map[string]string{}
	for _, segment := range segments {
		switch segment := segment.(type) {
		case *widget.HyperlinkSegment:
			found[segment.Text] = segment.URL.String()
		case *widget.ImageSegment:
			found["downloaded image"] = segment.Source.String()
		case widget.RichTextBlock:
			for text, address := range links(segment.Segments()) {
				found[text] = address
			}
		}
	}
	return found
}

func TestAnImageInAnAnswerIsALinkNotADownload(t *testing.T) {
	card, _ := newCard(t)
	answered(card, "q", `A chart: ![chart](https://example.com/chart.png "Sales by month") and ![](https://example.com/logo.png).`)
	if got := links(card.content.Segments); len(got) != 2 || got["Image: Sales by month"] != "https://example.com/chart.png" ||
		got["Image"] != "https://example.com/logo.png" {
		t.Fatalf("the image became %v", got)
	}
}

func TestBareAddressesBecomeLinksButCodeKeepsItsText(t *testing.T) {
	card, _ := newCard(t)
	answered(card, "q", "Sources: https://go.dev/doc/devel/release, and (https://example.com/a?b=1).\n\nRun `curl https://example.com/api` to check.")
	got := links(card.content.Segments)
	want := map[string]string{"https://go.dev/doc/devel/release": "https://go.dev/doc/devel/release", "https://example.com/a?b=1": "https://example.com/a?b=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("links are %v, want %v", got, want)
	}
	if text := card.content.String(); !strings.Contains(text, ", and (") || !strings.Contains(text, "curl https://example.com/api") {
		t.Fatalf("the text around the links changed: %q", text)
	}
}

func TestOnlyWebAndMailLinksCanBeOpened(t *testing.T) {
	card, _ := newCard(t)
	answered(card, "q", "[docs](https://go.dev) [mail](mailto:a@b.c) [passwords](file:///etc/passwd) [settings](ms-settings:privacy)")
	got := links(card.content.Segments)
	if len(got) != 2 || got["docs"] == "" || got["mail"] == "" {
		t.Fatalf("openable links are %v", got)
	}
	if text := card.content.String(); !strings.Contains(text, "passwords") || !strings.Contains(text, "settings") {
		t.Fatalf("the text of a refused link was lost: %q", text)
	}
}

// A fractional size is rounded one way by Fyne and the other by the native placement, and the card shakes between them.
func TestTheCardOpensAtAWholeNumberOfPixels(t *testing.T) {
	for _, size := range config.TextSizes {
		for _, style := range config.CardStyles {
			for _, question := range []string{"q", strings.Repeat("what do you think about the plan ", 7)} {
				t.Run(fmt.Sprintf("%s-%s-%d", size, style, len(question)), func(t *testing.T) {
					card, app := newCard(t)
					app.Settings().SetTheme(newAppTheme(nil))
					card.SetStyle(style)
					card.SetTextSize(size)
					answered(card, question, "The plan is sound but the timeline is tight.")
					if h := card.size.Height; h != float32(math.Ceil(float64(h))) {
						t.Fatalf("the card opened %v tall", h)
					}
				})
			}
		}
	}
}

func TestALengthOnWholePixelsConvertsTheSameWayBackAndForth(t *testing.T) {
	for _, scale := range []float32{1, 1.25, 1.3, 1.5, 1.75, 2, 2.25} {
		for pixels := 1; pixels <= 1200; pixels++ {
			reported := float32(pixels) / scale
			if got := screenPixels(onPixel(reported, scale), scale); got != pixels {
				t.Fatalf("scale %v: a window %d pixels tall is laid out at %v, which Fyne sizes to %d pixels", scale, pixels, reported, got)
			}
		}
		for v := float32(50); v < 600; v += 0.37 {
			if length := onPixel(v, scale); onPixel(length, scale) != length {
				t.Fatalf("scale %v: %v snaps to %v, then again to %v", scale, v, length, onPixel(length, scale))
			}
		}
	}
}

func TestACodeBlockTakesTheCardsColoursOverADarkApp(t *testing.T) {
	card, app := newCard(t)
	variant := theme.VariantDark
	app.Settings().SetTheme(newAppTheme(&variant))
	card.SetStyle(config.CardStylePaper)
	answered(card, "Q", "```\nfmt.Println(1)\n```\n\n> ```\n> quoted()\n> ```")

	var blocks []*cardCode
	for _, segment := range card.content.Segments {
		if found, ok := segment.(*cardCode); ok {
			blocks = append(blocks, found)
		}
	}
	if len(blocks) != 2 {
		t.Fatalf("found %d code blocks, want 2", len(blocks))
	}

	want := card.cardTheme().Color(theme.ColorNameInputBackground, theme.VariantLight)
	panel := blocks[0].Visual().(*fyne.Container).Objects[0].(*canvas.Rectangle)
	if panel.FillColor != want {
		t.Errorf("the code panel is %v, want the paper card's %v", panel.FillColor, want)
	}
	if _, ok := blocks[1].Visual().(*fyne.Container).Objects[0].(*fyne.Container); !ok {
		t.Error("quoted code lost its indent")
	}
}

func TestTasksAndRulesTakeTheCardsColoursAndCannotBeTicked(t *testing.T) {
	card, app := newCard(t)
	variant := theme.VariantDark
	app.Settings().SetTheme(newAppTheme(&variant))
	card.SetStyle(config.CardStylePaper)
	answered(card, "Q", "- [x] done\n- [ ] open\n\n---\n\nAfter.")

	var boxes int
	for _, object := range test.LaidOutObjects(card.content) {
		switch object.(type) {
		case *widget.Check:
			t.Fatal("a task is a check that can be ticked off")
		case *widget.Separator:
			t.Fatal("a rule took the app's separator colour")
		case *canvas.Image:
			boxes++
		}
	}
	if boxes != 2 {
		t.Errorf("drew %d task boxes, want 2", boxes)
	}

	done := findText(card.content.Segments, "done")
	if done == nil {
		t.Fatal("the task's text is gone")
	}
	want := card.cardTheme().Color(theme.ColorNameForeground, theme.VariantLight)
	if got := theme.CurrentForWidget(card.content).Color(done.Style.ColorName, variant); got != want {
		t.Errorf("a task reads %v, want the paper card's %v", got, want)
	}

	card.selection.SelectAll()
	if got := card.selection.SelectedText(); !strings.Contains(got, "done\n") || !strings.Contains(got, "open\nAfter.") {
		t.Errorf("copying the tasks gave %q", got)
	}
}

func TestATableLinkOpensOnlyWebAddresses(t *testing.T) {
	card, _ := newCard(t)
	answered(card, "Q", "| a | b |\n|---|---|\n| [web](https://example.com) | [file](file:///etc/passwd) [share](smb://host/share) |")

	var links []string
	for _, segment := range card.content.Segments {
		table, ok := segment.(*cardTable)
		if !ok {
			continue
		}
		for _, object := range test.LaidOutObjects(table.Visual()) {
			if link, ok := object.(*widget.Hyperlink); ok {
				links = append(links, link.URL.String())
			}
		}
	}
	if len(links) != 1 || links[0] != "https://example.com" {
		t.Fatalf("the table's links are %v, want only https://example.com", links)
	}
}
