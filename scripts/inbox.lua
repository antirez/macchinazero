-- One position per comment, ordered by its own publication or its newest
-- incoming reply. Only signed comments have an owner to index. A person
-- replying to themselves gets a new row, never a duplicate in the old one.
local function trackComment(p,id,author,seq,parent,recipient)
    if author and redis.call('HEXISTS',p..'u:'..author,'created') == 1 then
        redis.call('ZADD',p..'activity:'..author,'GT',seq,id)
    end
    if recipient then
        redis.call('ZADD',p..'answers:'..parent,seq,id)
        redis.call('ZADD',p..'activity:'..recipient,'GT',seq,parent)
    end
end

-- Publishing and unhiding a comment use the same indexes. Restoring the
-- original sequence preserves chronology and the reader's subscription cutoff.
local function indexComment(p,id,root,parent,sub,author,seq,unread)
    local call = redis.call
    local function add(key) call('ZADD',p..key,seq,id) end
    call('HINCRBY',p..'i:'..root,'count',1)
    add(feedKey('comments',sub))
    if parent == root then add('responses:'..root) end
    local recipient = call('HGET',p..'i:'..parent,'author')
    local direct
    if recipient and recipient ~= author and call('HGET',p..'u:'..recipient,'created') then
        add('replies:'..recipient)
        if parent ~= root then
            direct = recipient
            add('direct:'..recipient)
            if unread then add('alerts:'..recipient) end
        end
    end
    trackComment(p,id,author,seq,parent,direct)
    invalidateItem(p,sub,root,false)
end

-- Remove a reply from public feeds and inboxes together, whether it was hidden,
-- erased by its author or removed with the surrounding discussion.
local function removeReply(p,sub,parent,id,hiding)
    local comments = p..feedKey('comments',sub)
    redis.call('ZREM',comments,id)
    local author = redis.call('HGET',p..'i:'..id,'author')
    -- Keep a placeholder while the member still has replies to read.
    if author and redis.call('ZCARD',p..'answers:'..id) == 0 then
        redis.call('ZREM',p..'activity:'..author,id)
    end
    if not parent then return end
    redis.call('ZREM',p..'responses:'..parent,id)
    local recipient = redis.call('HGET',p..'i:'..parent,'author')
    if not recipient then return end
    redis.call('ZREM',p..'replies:'..recipient,id)
    redis.call('ZREM',p..'direct:'..recipient,id)
    if redis.call('ZREM',p..'alerts:'..recipient,id) == 1 and hiding then
        redis.call('HSET',p..'i:'..id,'hidden_unread',1)
    end
    local answers = p..'answers:'..parent
    if redis.call('ZREM',answers,id) == 0 then return end
    local latest = redis.call('ZREVRANGE',answers,0,0,'WITHSCORES')[2]
    local seq = latest or redis.call('ZSCORE',comments,parent)
    if seq then
        -- Never recreate the index of a departing member during erasure.
        redis.call('ZADD',p..'activity:'..recipient,'XX',seq,parent)
    else
        redis.call('ZREM',p..'activity:'..recipient,parent)
    end
end

-- Mentions live in the same inbox as replies. A direct reply alert already
-- reaches the parent author, so a duplicate mention there only keeps the link.
local function validMentionName(name)
    if not name or #name < 3 or #name > 16 then return false end
    return string.match(name, '^[a-z0-9][a-z0-9_]*$') ~= nil
end

local function mentionSkip(p, root, parent, author)
    if not parent or parent == root or parent == '0' then return nil end
    local recipient = redis.call('HGET', p..'i:'..parent, 'author')
    if recipient and recipient ~= author and redis.call('HGET', p..'u:'..recipient, 'created') then
        return recipient
    end
end

local function mentionRecipients(p, root, parent, author, candidates)
    local names, seen = {}, {}
    local skip = mentionSkip(p, root, parent, author)
    for name in string.gmatch(candidates or '', '%S+') do
        if validMentionName(name) and name ~= author and name ~= skip and not seen[name]
            and redis.call('HGET', p..'u:'..name, 'created') then
            seen[name] = true
            names[#names+1] = name
        end
    end
    return names
end

local function publishMentions(p, id, root, parent, author, seq, candidates)
    local names = mentionRecipients(p, root, parent, author, candidates)
    if #names == 0 then return end
    for _, name in ipairs(names) do
        redis.call('ZADD', p..'mentions:'..name, seq, id)
        redis.call('ZADD', p..'alerts:'..name, seq, id)
    end
    redis.call('HSET', p..'i:'..id, 'mentions', table.concat(names, ' '))
end

local function updateMentions(p, id, root, parent, author, seq, candidates)
    local item = p..'i:'..id
    local old = redis.call('HGET', item, 'mentions') or ''
    local oldSet = {}
    for name in string.gmatch(old, '%S+') do oldSet[name] = true end
    local names = mentionRecipients(p, root, parent, author, candidates)
    local newSet = {}
    for _, name in ipairs(names) do
        newSet[name] = true
        if not oldSet[name] then
            redis.call('ZADD', p..'mentions:'..name, seq, id)
            redis.call('ZADD', p..'alerts:'..name, seq, id)
        end
    end
    for name in pairs(oldSet) do
        if not newSet[name] then
            redis.call('ZREM', p..'mentions:'..name, id)
            redis.call('ZREM', p..'alerts:'..name, id)
        end
    end
    if #names == 0 then
        redis.call('HDEL', item, 'mentions')
    else
        redis.call('HSET', item, 'mentions', table.concat(names, ' '))
    end
end

local function dropMentions(p, id, hiding)
    local item = p..'i:'..id
    local names = redis.call('HGET', item, 'mentions') or ''
    local kept = {}
    for name in string.gmatch(names, '%S+') do
        redis.call('ZREM', p..'mentions:'..name, id)
        if redis.call('ZREM', p..'alerts:'..name, id) == 1 and hiding then
            kept[#kept+1] = name
        end
    end
    if hiding then
        if #kept > 0 then
            redis.call('HSET', item, 'hidden_mentions_unread', table.concat(kept, ' '))
        else
            redis.call('HDEL', item, 'hidden_mentions_unread')
        end
    else
        redis.call('HDEL', item, 'mentions', 'hidden_mentions_unread')
    end
end

local function restoreMentions(p, id, seq)
    local item = p..'i:'..id
    local names = redis.call('HGET', item, 'mentions') or ''
    local unread = redis.call('HGET', item, 'hidden_mentions_unread') or ''
    for name in string.gmatch(names, '%S+') do
        if redis.call('HGET', p..'u:'..name, 'created') then
            redis.call('ZADD', p..'mentions:'..name, seq, id)
        end
    end
    for name in string.gmatch(unread, '%S+') do
        if redis.call('HGET', p..'u:'..name, 'created') then
            redis.call('ZADD', p..'alerts:'..name, seq, id)
        end
    end
    redis.call('HDEL', item, 'hidden_mentions_unread')
end
