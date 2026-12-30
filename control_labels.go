package main

import "html/template"

// Shared by all requests in one language. These escaped labels are used
// only in text and quoted attributes, never for URLs or user content.
type controlsText struct {
	removeName           template.HTML
	emptyPicker          template.HTML
	vote, undo           [4]template.HTML
	branch               template.HTML
	cancel               template.HTML
	collapseBranch       template.HTML
	commentReactions     template.HTML
	context              template.HTML
	delete               template.HTML
	downvote             template.HTML
	edit                 template.HTML
	edited               template.HTML
	goToParent           template.HTML
	inReplyTo            template.HTML
	includingYours       template.HTML
	logInToDownvote      template.HTML
	logInToReply         template.HTML
	logInToSave          template.HTML
	logInToUpvote        template.HTML
	moderate             template.HTML
	moderatorHere        template.HTML
	new                  template.HTML
	next                 template.HTML
	nextBranch           template.HTML
	originalTime         template.HTML
	parent               template.HTML
	react                template.HTML
	reactions            template.HTML
	removeBookmark       template.HTML
	reply                template.HTML
	report               template.HTML
	reported             template.HTML
	save                 template.HTML
	share                template.HTML
	upvote               template.HTML
	upvote2Streetcred    template.HTML
	upvoteFor2Streetcred template.HTML
	viewInThread         template.HTML
	votingIsClosed       template.HTML
	youChose             template.HTML
	yourComment          template.HTML
	yours                template.HTML
	deletedStory         template.HTML
	editStory            template.HTML
}

var enControls, itControls = buildControls(english), buildControls(italian)

func (l locale) controlsText() *controlsText {
	if l == italian {
		return &itControls
	}
	return &enControls
}

func buildControls(l locale) controlsText {
	b := markup{lang: l}
	c := controlsText{
		removeName:           b.label("action.remove_name"),
		branch:               b.label("action.branch"),
		cancel:               b.label("action.cancel"),
		collapseBranch:       b.label("action.collapse_branch"),
		commentReactions:     b.label("action.comment_reactions"),
		context:              b.label("action.context"),
		delete:               b.label("action.delete"),
		downvote:             b.label("action.downvote"),
		edit:                 b.label("action.edit"),
		edited:               b.label("action.edited"),
		goToParent:           b.label("action.go_to_the_parent_comment_by"),
		inReplyTo:            b.label("action.in_reply_to"),
		includingYours:       b.label("action.including_yours"),
		logInToDownvote:      b.label("action.log_in_to_downvote"),
		logInToReply:         b.label("action.log_in_to_reply"),
		logInToSave:          b.label("action.log_in_to_save"),
		logInToUpvote:        b.label("action.log_in_to_upvote"),
		moderate:             b.label("action.moderate"),
		moderatorHere:        b.label("action.moderator_in_this_community"),
		new:                  b.label("action.new"),
		next:                 b.label("action.next"),
		nextBranch:           b.label("action.next_branch"),
		originalTime:         b.label("action.original_time"),
		parent:               b.label("action.parent"),
		react:                b.label("action.react"),
		reactions:            b.label("action.reactions"),
		removeBookmark:       b.label("action.remove_bookmark"),
		reply:                b.label("action.reply"),
		report:               b.label("action.report"),
		reported:             b.label("action.reported"),
		save:                 b.label("action.save"),
		share:                b.label("action.share"),
		upvote:               b.label("action.upvote"),
		upvote2Streetcred:    b.label("action.upvote_2_streetcred"),
		upvoteFor2Streetcred: b.label("action.upvote_for_2_streetcred"),
		viewInThread:         b.label("action.view_this_comment_in_the_full_thread"),
		votingIsClosed:       b.label("action.voting_is_closed"),
		youChose:             b.label("action.you_chose"),
		yourComment:          b.label("action.your_comment"),
		yours:                b.label("action.yours"),
		deletedStory:         b.label("title.deleted_story"),
		editStory:            b.label("title.edit_story"),
	}
	for _, cost := range []int64{2, 3} {
		costLabel := b.label("action.down_cost", cost)
		tip := b.label("action.down_tip", cost)
		b.Reset()
		b.put(`<button name="action" value="up" aria-label="`, c.upvoteFor2Streetcred, `" data-tip="`, c.upvote2Streetcred, `">`, icon("up"))
		b.put(`</button><button name="action" class="down-arrow" value="down" data-cost="`, decimal(cost),
			`" aria-label="`, costLabel, `" data-tip="`, tip, `">`,
			icon("down"))
		c.vote[cost] = b.html()
		b.Reset()
		b.put(`<button name="action" value="undo" aria-label="`, b.label("action.refund", cost), `" data-tip="`, b.label("action.undo", cost), `">`)
		c.undo[cost] = b.html()
	}
	b.ui = &c
	b.Reset()
	b.reactionPicker(&item{}, false)
	c.emptyPicker = b.html()
	return c
}
