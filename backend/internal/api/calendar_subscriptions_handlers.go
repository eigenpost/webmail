package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/eigenpost/webmail/backend/internal/calendar"
)

// CalendarSubscriptionStore keeps each person's calendar subscriptions. *calendar.Store
// implements it; every call is scoped to the user, another's reads as calendar.ErrNotFound.
type CalendarSubscriptionStore interface {
	Subscriptions(ctx context.Context, userID string) ([]calendar.Subscription, error)
	Subscription(ctx context.Context, userID, id string) (calendar.Subscription, error)
	AddSubscription(ctx context.Context, userID string, sub calendar.Subscription) (calendar.Subscription, error)
	UpdateSubscription(ctx context.Context, userID, id string, name, color *string, colorSet bool) (calendar.Subscription, error)
	DeleteSubscription(ctx context.Context, userID, id string) (link string, stillUsed bool, err error)
}

// CalendarSubscriptions is what the subscription routes need.
type CalendarSubscriptions struct {
	Store CalendarSubscriptionStore
	Feeds *calendar.Feeds
}

const calendarSubscriptionsRoute = "/api/v1/calendar-subscriptions"

// CalendarSubscriptionRoutes are the routes NewCalendarSubscriptionHandlers serves.
var CalendarSubscriptionRoutes = []string{
	"GET " + calendarSubscriptionsRoute, "POST " + calendarSubscriptionsRoute,
	"PATCH " + calendarSubscriptionsRoute + "/{subscriptionID}", "DELETE " + calendarSubscriptionsRoute + "/{subscriptionID}",
	"GET " + calendarSubscriptionsRoute + "/{subscriptionID}/events",
}

// NewCalendarSubscriptionHandlers serves the caller's calendar subscriptions and their
// events. Mount it behind RequireAccessToken.
func NewCalendarSubscriptionHandlers(s CalendarSubscriptions) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(CalendarSubscriptionRoutes[0], s.list)
	mux.HandleFunc(CalendarSubscriptionRoutes[1], s.add)
	mux.HandleFunc(CalendarSubscriptionRoutes[2], s.update)
	mux.HandleFunc(CalendarSubscriptionRoutes[3], s.remove)
	mux.HandleFunc(CalendarSubscriptionRoutes[4], s.events)
	return mux
}

// subscriptionView is a subscription with its copy's state.
type subscriptionView struct {
	calendar.Subscription
	Stale     bool       `json:"stale"`
	FetchedAt *time.Time `json:"fetchedAt"`
}

// view describes sub from the copy in memory, without fetching: a link not read since the
// server started has no copy yet, and fetchedAt is null.
func (s CalendarSubscriptions) view(sub calendar.Subscription) subscriptionView {
	v := subscriptionView{Subscription: sub}
	if at, stale, ok := s.Feeds.Status(sub.URL); ok {
		at = at.UTC()
		v.FetchedAt, v.Stale = &at, stale
	}
	return v
}

func writeSubscriptionError(w http.ResponseWriter, r *http.Request, err error, status int) {
	var field *calendar.FieldError
	switch {
	case errors.As(err, &field):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": field.Field, "message": "invalid " + field.Field + ": " + field.Reason})
	case errors.Is(err, calendar.ErrSubscriptionExists):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "subscription_exists", "message": "Already subscribed"})
	case errors.Is(err, calendar.ErrTooManySubscriptions):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "too_many_subscriptions", "message": "At most 20 subscriptions"})
	case errors.Is(err, calendar.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": msgNotFound})
	case errors.Is(err, calendar.ErrNotACalendar) && status != http.StatusBadGateway:
		writeJSON(w, status, map[string]any{"error": "not_a_calendar", "message": "Not a calendar"})
	case errors.Is(err, calendar.ErrFeedUnreachable), errors.Is(err, calendar.ErrNotACalendar):
		logMailError(r, "feed_unreachable", err)
		writeJSON(w, status, map[string]any{"error": "feed_unreachable", "message": feedUnreachableMessage})
	default:
		writeInternalError(w, r, err)
	}
}

// feedUnreachableMessage names no address, so it is safe in a 502 too.
const feedUnreachableMessage = "Couldn't open the link"

func (s CalendarSubscriptions) list(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	subs, err := s.Store.Subscriptions(r.Context(), uid)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	out := make([]subscriptionView, 0, len(subs))
	for _, sub := range subs {
		out = append(out, s.view(sub))
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": out})
}

func (s CalendarSubscriptions) add(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	var body struct {
		URL string `json:"url"`
		calendarBody
	}
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	link, err := calendar.NormalizeFeedURL(body.URL)
	if err != nil {
		writeSubscriptionError(w, r, &calendar.FieldError{Field: "url", Reason: "must be an http, https, webcal or webcals link of at most 2,048 characters"}, 0)
		return
	}
	name, err := body.name()
	if err == nil && name == nil {
		err = &calendar.FieldError{Field: "name", Reason: "is required"}
	}
	var checkedName string
	if err == nil {
		checkedName, err = calendar.CheckName(*name)
	}
	if err != nil {
		writeSubscriptionError(w, r, err, 0)
		return
	}
	color, _, err := body.color()
	if err == nil {
		color, err = calendar.CheckColor(color)
	}
	if err != nil {
		writeSubscriptionError(w, r, err, 0)
		return
	}
	// The limit and a repeat are answered before the link is fetched; the store checks again.
	existing, err := s.Store.Subscriptions(r.Context(), uid)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	for _, sub := range existing {
		if sub.URL == link {
			writeSubscriptionError(w, r, calendar.ErrSubscriptionExists, 0)
			return
		}
	}
	if len(existing) >= calendar.MaxSubscriptions {
		writeSubscriptionError(w, r, calendar.ErrTooManySubscriptions, 0)
		return
	}
	if _, err := s.Feeds.Get(r.Context(), link); err != nil {
		writeSubscriptionError(w, r, err, http.StatusUnprocessableEntity)
		return
	}
	sub, err := s.Store.AddSubscription(r.Context(), uid, calendar.Subscription{URL: link, Name: checkedName, Color: color})
	if err != nil {
		writeSubscriptionError(w, r, err, 0)
		return
	}
	writeJSON(w, http.StatusCreated, s.view(sub))
}

func (s CalendarSubscriptions) update(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	var body calendarBody
	if !decodeJSON(w, r, &body, invalidRequestBody) {
		return
	}
	name, err := body.name()
	if err == nil && name != nil {
		var checked string
		checked, err = calendar.CheckName(*name)
		name = &checked
	}
	if err != nil {
		writeSubscriptionError(w, r, err, 0)
		return
	}
	color, colorSet, err := body.color()
	if err == nil {
		color, err = calendar.CheckColor(color)
	}
	if err == nil && name == nil && !colorSet {
		err = &calendar.FieldError{Field: "name", Reason: "name or color is needed"}
	}
	if err != nil {
		writeSubscriptionError(w, r, err, 0)
		return
	}
	sub, err := s.Store.UpdateSubscription(r.Context(), uid, r.PathValue("subscriptionID"), name, color, colorSet)
	if err != nil {
		writeSubscriptionError(w, r, err, 0)
		return
	}
	writeJSON(w, http.StatusOK, s.view(sub))
}

func (s CalendarSubscriptions) remove(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	link, stillUsed, err := s.Store.DeleteSubscription(r.Context(), uid, r.PathValue("subscriptionID"))
	if err != nil {
		writeSubscriptionError(w, r, err, 0)
		return
	}
	if !stillUsed {
		s.Feeds.Drop(link)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s CalendarSubscriptions) events(w http.ResponseWriter, r *http.Request) {
	uid, ok := userID(w, r)
	if !ok {
		return
	}
	from, to, ok := eventRange(w, r)
	if !ok {
		return
	}
	sub, err := s.Store.Subscription(r.Context(), uid, r.PathValue("subscriptionID"))
	if err != nil {
		writeSubscriptionError(w, r, err, 0)
		return
	}
	feed, err := s.Feeds.Get(r.Context(), sub.URL)
	if err != nil {
		writeSubscriptionError(w, r, err, http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": feed.Events(sub.ID, from, to), "stale": feed.Stale})
}
