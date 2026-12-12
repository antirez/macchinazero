-- Validate and charge before publishing, all in one transaction. Reports
-- and moderator actions are separate from the publication path.
local p, op, now, user, id = ARGV[1], ARGV[2], tonumber(ARGV[3]), ARGV[4], ARGV[5]
local call = redis.call
local item = p..'i:'..id
local account = p..'u:'..user
local function get(key, field) return call('HGET', key, field) end
local function index(name, rank) call('ZADD', p..name, rank, id) end

local function publish(root, parent, sub, author)
    -- Only committed posts get a sequence number for "Since last visit".
    local seq = call('INCR', p..'published')
    call('HSET', item, 'status', 'live', 'time', now, 'seq', seq)
    if id == root then
        local link = get(item,'duplicate')
        if link then call('SET',p..'url:'..link,id,'EX',604800) end
        local top = feedKey('top',sub)
        index(feedKey('new',sub),seq)
        if sub ~= '' then call('ZADD',p..'directory','GT',now,sub) end
        index(top,now)
        recordFront(p,top,id,now)
        for word in string.gmatch(get(item,'terms') or '', '%S+') do
            index('word:'..word, seq)
            call('ZREMRANGEBYRANK',p..'word:'..word,0,-501)
        end
        call('HDEL',item,'terms')
    else
        call('HINCRBY', p..'i:'..root, 'count', 1)
        index('thread:'..root, seq)
        index('comments', seq)
        local recipient = get(p..'i:'..parent, 'author')
        if recipient and recipient ~= author and get(p..'u:'..recipient,'created') then
            index('replies:'..recipient, seq)
            -- Reading a reply clears the alert but keeps its place in
            -- the direct history, even on a very busy story.
            if parent ~= root then
                index('direct:'..recipient,seq)
                index('alerts:'..recipient,seq)
            end
        end
    end
    if not string.match(author, '^ghost%-') then
        index('by:'..author, seq)
        call('HINCRBY', p..'u:'..author, 'accepted', 1)
    end
    call('INCR', p..'revision')
    return 'live'
end

if op ~= 'submit' then return '!Unknown submission operation.' end
local root, parent, sub, duplicate, ticket, alias = unpack(ARGV, 6)
local story = root == id
local anonymous = ticket ~= ''
local author = user
if story then
    if sub ~= '' and not call('ZSCORE', p..'subs', sub) then return '!Choose an open community.' end
    if duplicate ~= '' and call('EXISTS', p..'url:'..duplicate) == 1 then
        return '!This link was already published in the past seven days.'
    end
else
    if get(p..'i:'..root,'status') ~= 'live' or get(p..'i:'..parent,'root') ~= root
        or get(p..'i:'..parent,'status') ~= 'live' then
        return '!The parent is unavailable.'
    end
    -- A stale reply form may arrive while a retired author's work is
    -- queued for cleanup. Never re-create that member's inbox.
    for _,target in ipairs({root,parent}) do
        local by = get(p..'i:'..target,'author')
        if not by or not (string.match(by,'^ghost%-') or get(p..'u:'..by,'created')) then
            return '!The parent is unavailable.'
        end
    end
    sub = get(p..'i:'..root,'sub')
    -- Pinned feedback threads stay open. Check the current placement at
    -- publication so an unpin also closes a stale reply form.
    if now - tonumber(get(p..'i:'..root,'time')) >= 1209600
        and get(p..'pins',feedKey('top',sub)) ~= root then
        return '!This discussion is closed.'
    end
end

if anonymous then
    -- The signed pass was purchased separately. Never pass an account name
    -- into this branch, even for logged-in browsers.
    if user ~= '' or not story then return '!Invalid anonymous submission.' end
    if not call('SET', p..'used:'..ticket, 1, 'NX', 'EX', 2678400) then return '!Pass already spent.' end
    author = alias
else
    local created = get(account,'created')
    if not created then return '!Sign in first.' end
    local founder = get(account,'founder') == '1'
    local cost = story and 4 or 1
    local balance = tonumber(get(account,'balance'))
    if balance < cost then return '!Not enough streetcred.' end
    if not founder then
        local limit = story and 4 or 60
        local kind = story and 'story:' or 'comment:'
        local daily = p..kind..user..':'..math.floor(now/86400)
        if tonumber(call('GET', daily) or 0) >= limit then return '!Daily posting limit reached. Try again tomorrow.' end
        if not call('SET', p..'cool:'..kind..user, 1, 'NX', 'EX', story and 600 or 30) then
            return '!Give others a moment before posting again.'
        end
        call('INCR', daily)
        call('EXPIRE', daily, 86400)
    end
    change(p,now,user,-cost,story and 'story' or 'comment',id)
    call('HSET', account, 'active', now)
end
if duplicate ~= '' then
    call('HSET', item, 'duplicate', duplicate)
end
call('HSET', item, 'root', root, 'parent', parent, 'author', author, 'sub', sub, 'time', now)
if story then call('HSET', item, 'terms', ARGV[12]) end
return publish(root, parent, sub, author)
