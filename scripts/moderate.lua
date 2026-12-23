-- All visibility changes share one cleanup path. Authors and moderators
-- have separate permissions. Reporting never changes the item's visibility.
local p, op, now, user, id = ARGV[1], ARGV[2], tonumber(ARGV[3]), ARGV[4], ARGV[5]
local call = redis.call
local item = p..'i:'..id
local account = p..'u:'..user
local function field(name) return call('HGET', item, name) end
local root, author = field('root'), field('author')
local state = root and call('HGET',p..'i:'..root,'status')
local status = field('status')
local unhide = op == 'unhide' and status == 'removed' and root ~= id
if (status ~= 'live' and not unhide) or (state ~= 'live' and state ~= 'discussion') then
    return '!Item unavailable.'
end

-- A pending report survives edits. A checked report prevents repeats
-- only until the author edits the item. Neither set grows per edit.
local queue, reports = p..'check', p..'reports:'..id
local sub = field('sub')
-- Leave privacy reporting, deletion and removal of attribution available.
if op ~= 'delete' and op ~= 'anonymize' and not (op == 'report' and ARGV[8] == 'privacy')
    and barred(p,user,sub,now) then return restriction end
local onVersion = p..'reported-version:'..id
local reasons = p..'reasons:'..id
if op == 'report' then
    if author == user or not call('HGET',account,'created') then
        return '!You can only report another member’s story or comment.'
    end
    if call('SISMEMBER',reports,user) == 1 or call('SISMEMBER',onVersion,user) == 1 then
        return 'reported'
    end
    if ARGV[9] and ARGV[9] ~= (field('version') or '0') then
        return '!This item changed. Reload and read the new version before reporting.'
    end
    local daily = p..'report-limit:'..user..':'..siteDay
    if tonumber(call('GET',daily) or 0) >= 10 then return '!Daily report limit reached.' end
    -- Derive the price here. A privacy flag needs one human review even
    -- when the reporter has no balance. All reasons share the abuse limits.
    local privacy = ARGV[8] == 'privacy'
    if not privacy then
        if tonumber(call('HGET',account,'balance')) < 1 then return '!Reporting costs 1 streetcred.' end
        change(p,now,user,-1,'report',id)
    end
    call('INCR',daily)
    call('EXPIRE',daily,dailyTTL)
    call('SADD',reports,user)
    call('SADD',onVersion,user)
    call('HINCRBY',reasons,ARGV[8] or 'other',1)
    local count = call('HINCRBY',item,'reports',1)
    if (privacy or count >= tonumber(ARGV[6])) and call('ZADD',queue,'NX',now,id) == 1 then
        call('ZADD',queue..':'..sub,now,id)
        if not privacy and ARGV[7] == '1' then call('ZADD',p..'screen',now,id) end
    end
    if privacy then
        call('ZREM',p..'screen',id)
        call('HDEL',item,'review')
    end
    return 'reported'
end

-- Only old, never-edited stories need their terms supplied by Go. Once
-- edited, the current list also protects a concurrent moderator removal.
local oldWords = field('terms') or ARGV[6]
local function unindex()
    for word in string.gmatch(oldWords,'%S+') do call('ZREM',p..'word:'..word,id) end
end

local deleting = op == 'delete'
if op == 'edit' or deleting or op == 'anonymize' then
    if author ~= user or not call('HGET',account,'created') then return '!Item unavailable.' end
    if op == 'edit' and now >= tonumber(field('time')) + 86400 then
        return '!The 24-hour window has closed.'
    end
    if (field('version') or '0') ~= ARGV[7] then return '!This item changed. Reload before continuing.' end
    local expired = now >= tonumber(field('time')) + deleteWindow
    if op == 'anonymize' then
        if not expired then return '!You can remove your name after seven days.' end
        local alias, fingerprint = ARGV[8], ARGV[9]
        if not alias or not string.match(alias,'^ghost%-[0-9a-f]+$') or not fingerprint then
            return '!Invalid request.'
        end
        detachItem(p,id,user,alias)
        local journal = p..'retired'
        call('ZADD',journal,'NX',call('ZCARD',journal)+1,fingerprint)
        return 'detached'
    end
    if deleting and expired then
        local policy = call('HGET',account,'comment_choice_v1')
        if root == id or field('archive') == '1' or policy == 'accepted-v2' or policy == 'extend' then
            return '!After seven days you can remove your name. For privacy requests, contact the operator through Privacy.'
        end
    end
    if op == 'edit' then
        local body = ARGV[13] -- Present only for a changed story body, including a clear.
        -- Two long versions can have the same opening. Go compares full
        -- text, and the version check above serializes concurrent edits.
        if not body and field('replacement') == ARGV[8] then
            return 'unchanged'
        end
        local price = tonumber(ARGV[14])
        local extra = price and price - tonumber(field('story_paid') or '4') or 0
        if extra > 0 and tonumber(call('HGET',account,'balance')) < extra then
            return '!Not enough streetcred for this longer story.'
        end
        if root == id then
            if field('replacement') ~= ARGV[8] then call('INCR',p..'title-revision') end
            if body then
                -- Shrinking a story keeps the highest price already paid.
                if extra > 0 then
                    change(p,now,user,-extra,'extension',id)
                    call('HSET',item,'story_paid',price)
                end
                if ARGV[15] and ARGV[15] ~= '' then
                    call('SET',item..':article',ARGV[15])
                    call('HSET',item,'article',1)
                elseif field('article') then
                    call('DEL',item..':article')
                    call('HDEL',item,'article')
                end
                call('HSET',item,'story_text',body)
            end
            if oldWords ~= ARGV[9] then
                unindex()
                for word in string.gmatch(ARGV[9],'%S+') do
                    local index = p..'word:'..word
                    call('ZADD',index,field('seq'),id)
                    call('ZREMRANGEBYRANK',index,0,-501)
                end
                call('HSET',item,'terms',ARGV[9])
            end
        end
        -- Title-only edits omit these lists.
        if ARGV[10] then
            setMentions(p,id,root,author,field('seq'),ARGV[10])
            setCommunityLinks(p,item,now,ARGV[11])
            if ARGV[12] and ARGV[12] ~= '' then dropPreviews(p,item,ARGV[12]) end
        end
        call('HSET',item,'replacement',ARGV[8])
        call('HINCRBY',item,'version',1)
        -- Reports still count, but an old model label no longer applies.
        call('HDEL',item,'review')
        call('DEL',onVersion)
        invalidateItem(p,sub,root,root == id)
        return 'edited'
    end
    -- Keep tombstones and all descendants, even when the last visible
    -- comment has disappeared. Publication and this check are serialized.
    if root == id and (field('count') or call('ZCARD',p..'thread:'..id) > 0) then
        return '!A story with comments cannot be deleted.'
    end
elseif not moderates(account,sub) then
    return '!Moderator access required.'
end

if op == 'unhide' then
    -- A second hide supersedes any open confirmation, even without an edit.
    if not unhide or root ~= ARGV[6] or (field('hide_revision') or '0') ~= ARGV[7] then
        return '!This comment changed. Reload the moderation page.'
    end
    local seq, parent = field('seq'), field('parent')
    local signed = author and not string.match(author,'^ghost%-')
    if not seq or not parent or not author or (signed and not call('HGET',p..'u:'..author,'created')) then
        return '!Comment unavailable.'
    end
    call('HSET',item,'status','live','checked_by',user,'checked_at',now,'decision',op)
    indexComment(p,id,root,parent,sub,author,seq,field('hidden_unread'),true)
    setMentions(p,id,root,author,seq,field('mentions'),true)
    call('HDEL',item,'hidden_unread')
    if signed and call('ZADD',p..'by:'..author,seq,id) == 1 then
        call('ZADD',p..'by-comments:'..author,seq,id)
        call('HINCRBY',p..'u:'..author,'accepted',1)
    end
    logDecision(p,sub,now,user,op,id,root)
    return op
end

if op == 'pin' or op == 'unpin' or op == 'exclude' or op == 'restore' then
    if root ~= id then return '!Only stories can appear on Top.' end
    local pins = p..'pins'
    local feed, previous, version = ARGV[6], ARGV[7], ARGV[8]
    if feed ~= feedKey('top',sub) then
        return '!Choose a feed containing this story.'
    end
    -- Only a pinned story can be unpinned, and only an excluded one
    -- restored. Neither action implicitly changes the other setting.
    local current = call('HGET',pins,feed) or '0'
    local rssPosition = field('off_top')
    local excluded = rssPosition ~= false
    if previous ~= current or version ~= (field('version') or '0')
        or (op == 'unpin') ~= (current == id)
        or (op == 'restore') ~= excluded then
        return '!The story or its placement changed. Reload the moderation page.'
    end
    local top, rss = p..feed, p..'rss:'..feed
    if op == 'exclude' then
        -- Remember the original RSS sequence (zero if absent). Keep the
        -- first-appearance timestamp so a restore never syndicates twice.
        call('HSET',item,'off_top',call('ZSCORE',rss,id) or 0)
        call('ZREM',top,id)
        call('ZREM',rss,id)
    elseif op == 'restore' then
        local rank = storyRank(tonumber(field('time')),tonumber(field('score') or 0),now)
        call('HDEL',item,'off_top')
        call('ZADD',top,rank,id)
        if rssPosition ~= '0' then
            call('ZADD',rss,rssPosition,id)
            call('ZREMRANGEBYRANK',rss,0,-feedLimit-1)
        end
    else
        if op == 'pin' then
            call('HSET',pins,feed,id)
        else
            call('HDEL',pins,feed)
        end
        call('HSET',item,'pin_by',user,'pin_at',now,'pin_action',op,'pin_feed',feed)
        -- Replacing a pin can close the previous discussion immediately.
        invalidateThread(p,id)
        if current ~= '0' and current ~= id then invalidateThread(p,current) end
    end
    logDecision(p,sub,now,user,op,id,op == 'pin' and current or 0)
    recordFront(p,feed,id,now)
    invalidateFeed(p,feed)
    if feed == 'top' then invalidateFeed(p,'chat') end
    return op
end

local destination
if op == 'merge' then
    local target = p..'i:'..ARGV[7]
    if root ~= id or ARGV[7] == id or call('HGET',target,'root') ~= ARGV[7]
       or call('HGET',target,'status') ~= 'live' then return '!Choose a different live story.' end
    destination = call('HGET',target,'sub')
    if destination ~= sub and not siteAdmin(account) then
        return '!Choose a story in the same community.'
    end
    if call('HGET',target,'incoming') then return '!A merge is in progress. Try again shortly.' end
elseif op == 'keep' then
    if not call('ZSCORE',queue,id) then return '!Already checked.' end
elseif op ~= 'remove' and not deleting then
    return '!Invalid moderation action.'
end
if field('incoming') then return '!A merge is in progress. Try again shortly.' end
call('ZREM',queue,id)
call('ZREM',queue..':'..sub,id)
call('ZREM',p..'screen',id)
if not deleting then
    call('HSET',item,'checked_by',user,'checked_at',now,'decision',op)
    if op == 'merge' then
        logDecision(p,sub,now,user,op,id,ARGV[7])
        if destination ~= sub then logDecision(p,destination,now,user,op,id,ARGV[7]) end
    elseif root == id then
        logDecision(p,sub,now,user,op,id)
    else
        logDecision(p,sub,now,user,op == 'keep' and 'keep' or 'hide',id,root)
    end
end
call('HDEL',item,'review','reports')
call('DEL',reports,reasons)
if op == 'keep' then return 'kept' end

-- Leave immutable bodies private and keep thread positions stable. Removing
-- a story never walks a potentially unbounded list of replies or bookmarks.
if root == id and field('article') then
    call('DEL',item..':article')
    call('HDEL',item,'article')
end
if op == 'merge' then
    dropPreviews(p,item)
    call('HSET',item,'status','merging','into',ARGV[7])
    call('HSET',p..'i:'..ARGV[7],'incoming',id)
    call('ZADD',p..'merges',now,id)
else
    call('HSET',item,'status',deleting and 'deleted' or 'removed')
    if deleting and ARGV[8] then
        -- A restore from before deletion must not republish this item
        -- anonymously if the member later closes their account.
        local journal = p..'retired'
        call('ZADD',journal,'NX',call('ZCARD',journal)+1,ARGV[8])
    end
    if root == id or deleting then
        dropPreviews(p,item)
        call('HDEL',item,'replacement','story_text','terms','community_tags')
        call('ZADD',p..'purge',now,id)
    end
    local link = field('duplicate')
    if deleting and link and call('GET',p..'url:'..link) == id then
        call('DEL',p..'url:'..link)
    end
end
call('DEL',onVersion)
if not string.match(author,'^ghost%-') and call('HGET',p..'u:'..author,'created') then
    if call('ZREM',p..'by:'..author,id) == 1 then
        call('ZREM',p..(root == id and 'by-stories:' or 'by-comments:')..author,id)
        call('HINCRBY',p..'u:'..author,'accepted',-1)
        if root == id then call('HINCRBY',p..'u:'..author,'stories',-1) end
    end
end
if root == id then
    call('INCR',p..'title-revision')
    removeMentions(p,id)
    unlistStory(p,sub,id,now)
    unindex()
else
    call('HINCRBY',p..'i:'..root,'count',-1)
    if not deleting then call('HINCRBY',item,'hide_revision',1) end
    removeReply(p,sub,field('parent'),id,not deleting)
end
if op == 'merge' then
    invalidateMerge(p,id,sub,ARGV[7],destination)
else
    invalidateItem(p,sub,root,root == id)
end
return op
