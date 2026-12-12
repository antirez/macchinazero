-- All visibility changes share one cleanup path. Authors and moderators
-- have separate permissions. Reporting never changes the item's visibility.
local p, op, now, user, id = ARGV[1], ARGV[2], tonumber(ARGV[3]), ARGV[4], ARGV[5]
local call = redis.call
local item = p..'i:'..id
local account = p..'u:'..user
local function field(name) return call('HGET', item, name) end
local root, author = field('root'), field('author')
local state = root and call('HGET',p..'i:'..root,'status')
if field('status') ~= 'live' or (state ~= 'live' and state ~= 'discussion') then
    return '!Item unavailable.'
end

-- A pending report survives edits. A checked report prevents repeats
-- only until the author changes the comment. Neither set grows per edit.
local queue, reports = p..'check', p..'reports:'..id
local sub = field('sub')
local onVersion = p..'reported-version:'..id
local reasons = p..'reasons:'..id
if op == 'report' then
    if root == id or author == user or not call('HGET',account,'created') then
        return '!You can only report another member’s comment.'
    end
    if call('SISMEMBER',reports,user) == 1 or call('SISMEMBER',onVersion,user) == 1 then
        return 'reported'
    end
    if ARGV[9] and ARGV[9] ~= (field('version') or '0') then
        return '!This comment changed. Reload and read the new version before reporting.'
    end
    local daily = p..'report-limit:'..user..':'..math.floor(now/86400)
    if tonumber(call('GET',daily) or 0) >= 10 then return '!Daily report limit reached.' end
    if tonumber(call('HGET',account,'balance')) < 1 then return '!Reporting costs 1 streetcred.' end
    -- Charge only the first accepted report of this version. Never affect
    -- the author's balance or the public score.
    change(p,now,user,-1,'report',id)
    call('INCR',daily)
    call('EXPIRE',daily,86400)
    call('SADD',reports,user)
    call('SADD',onVersion,user)
    call('HINCRBY',reasons,ARGV[8] or 'other',1)
    local count = call('HINCRBY',item,'reports',1)
    if count >= tonumber(ARGV[6]) and call('ZADD',queue,'NX',now,id) == 1 then
        call('ZADD',queue..':'..sub,now,id)
        if ARGV[7] == '1' then call('ZADD',p..'screen',now,id) end
    end
    return 'reported'
end

-- A story can only be pinned on the feed it was submitted to.
local pins = p..'pins'
local top = feedKey('top',sub)
local function clearPin()
    if call('HGET',pins,top) == id then
        call('HDEL',pins,top)
        recordFront(p,top,id,now)
    end
end

-- Only old, never-edited stories need their terms supplied by Go. Once
-- edited, the current list also protects a concurrent moderator removal.
local oldWords = field('terms') or ARGV[6]
local function unindex()
    for word in string.gmatch(oldWords,'%S+') do call('ZREM',p..'word:'..word,id) end
end

local deleting = op == 'delete'
if op == 'edit' or deleting then
    if author ~= user or not call('HGET',account,'created') then return '!Item unavailable.' end
    if (op == 'edit' or root == id) and now >= tonumber(field('time')) + 86400 then
        return '!The 24-hour window has closed.'
    end
    if (field('version') or '0') ~= ARGV[7] then return '!This item changed. Reload before continuing.' end
    if op == 'edit' then
        -- Go names only the story fields that changed, including a clear.
        local changed = {}
        for i = 10, #ARGV, 2 do changed[ARGV[i]] = ARGV[i+1] end
        local body, link, key = changed.text, changed.url, changed.duplicate
        if field('replacement') == ARGV[8] and (not body or body == field('story_text'))
            and (not link or link == field('story_url')) then
            return 'unchanged'
        end
        -- Refuse before spending the quota. The same link with another
        -- anchor or tracking parameter keeps this story's reservation.
        if link and link ~= '' and (call('GET',p..'url:'..key) or id) ~= id then
            return '!This link was already published in the past seven days.'
        end
        -- A real edit invalidates guest pages immediately. Bound this work
        -- per author across all posts, without ever limiting deletion.
        local edits = p..'edits:'..user
        if #call('ZRANGEBYSCORE',edits,'('..(now-600),'+inf') >= 5 then
            return '!You can make five edits in ten minutes. Please wait.'
        end
        if #call('ZRANGEBYSCORE',edits,'('..(now-86400),'+inf') >= 20 then
            return '!You can make 20 edits in 24 hours.'
        end
        call('ZADD',edits,now,id..':'..ARGV[7])
        call('ZREMRANGEBYRANK',edits,0,-21)
        call('EXPIRE',edits,86400)
        if root == id then
            clearPin()
            if body then call('HSET',item,'story_text',body) end
            if link then
                -- Release the previous link. Reserve the new one until
                -- seven days after publication, like a submission.
                local old = field('duplicate')
                if old and old ~= key and call('GET',p..'url:'..old) == id then
                    call('DEL',p..'url:'..old)
                end
                if link == '' then
                    call('HDEL',item,'duplicate')
                else
                    call('HSET',item,'duplicate',key)
                    call('SET',p..'url:'..key,id,'EXAT',tonumber(field('time'))+604800)
                end
                call('HSET',item,'story_url',link)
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
        call('HSET',item,'replacement',ARGV[8])
        call('HINCRBY',item,'version',1)
        -- Reports still count, but an old model label no longer applies.
        call('HDEL',item,'review')
        call('DEL',onVersion)
        call('INCR',p..'revision')
        return 'edited'
    end
    -- Keep tombstones and all descendants, even when the last visible
    -- comment has disappeared. Publication and this check are serialized.
    if root == id and call('ZCARD',p..'thread:'..id) > 0 then
        return '!A story with comments cannot be deleted.'
    end
elseif not moderates(account,sub) then
    return '!Moderator access required.'
end

if op == 'pin' or op == 'unpin' then
    if root ~= id then return '!Only stories can be pinned.' end
    local feed, previous, version = ARGV[6], ARGV[7], ARGV[8]
    if feed ~= top then
        return '!Choose a feed containing this story.'
    end
    -- A stale preview cannot displace another moderator's choice or
    -- promote a title the moderator never saw.
    local current = call('HGET',pins,feed) or '0'
    if previous ~= current or version ~= (field('version') or '0')
        or (op == 'unpin') ~= (current == id) then
        return '!The story or pin changed. Reload the moderation page.'
    end
    if op == 'pin' then
        call('HSET',pins,feed,id)
    else
        call('HDEL',pins,feed)
    end
    call('HSET',item,'pin_by',user,'pin_at',now,'pin_action',op,'pin_feed',feed)
    logDecision(p,sub,now,user,op,id,op == 'pin' and current or 0)
    recordFront(p,feed,id,now)
    call('INCR',p..'revision')
    return op
end

if op == 'merge' then
    local target = p..'i:'..ARGV[7]
    if root ~= id or ARGV[7] == id or call('HGET',target,'root') ~= ARGV[7]
       or call('HGET',target,'status') ~= 'live' then return '!Choose a different live story.' end
    if call('HGET',target,'sub') ~= sub and not siteAdmin(account) then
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
        local destination = call('HGET',p..'i:'..ARGV[7],'sub')
        logDecision(p,sub,now,user,op,id,ARGV[7])
        if destination ~= sub then logDecision(p,destination,now,user,op,id,ARGV[7]) end
    elseif root == id then
        logDecision(p,sub,now,user,'remove',id)
    else
        logDecision(p,sub,now,user,op == 'keep' and 'keep' or 'hide',id,root)
    end
end
call('HDEL',item,'review','reports')
call('DEL',reports,reasons)
if op == 'keep' then return 'kept' end

-- Leave immutable bodies private and keep thread positions stable. Removing
-- a story never walks a potentially unbounded list of replies or bookmarks.
if op == 'merge' then
    call('HSET',item,'status','merging','into',ARGV[7])
    call('HSET',p..'i:'..ARGV[7],'incoming',id)
    call('ZADD',p..'merges',now,id)
else
    call('HSET',item,'status',deleting and 'deleted' or 'removed')
    if root == id or deleting then
        call('HDEL',item,'replacement','story_text','story_url','terms')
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
        call('HINCRBY',p..'u:'..author,'accepted',-1)
    end
end
if root == id then
    unlistStory(p,sub,id,now)
    unindex()
else
    call('ZREM',p..'comments',id)
    call('HINCRBY',p..'i:'..root,'count',-1)
    removeReply(p,field('parent'),id)
end
call('INCR',p..'revision')
return op
