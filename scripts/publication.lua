-- Common indexes for normal submissions and avatar publications. Allocate
-- the chronological position only after the caller has validated the write.
local function publishItem(p,id,root,parent,sub,author,now)
    local call = redis.call
    local function index(name, rank) call('ZADD', p..name, rank, id) end
    local seq = call('INCR', p..'published')
    call('HSET',p..'i:'..id,'root',root,'parent',parent,'author',author,'sub',sub,
         'status','live','time',now,'seq',seq)
    if id == root then
        local top = feedKey('top',sub)
        index(feedKey('new',sub),seq)
        updateDirectory(p,sub,now-directoryLifetime)
        index(top,now)
        recordFront(p,top,id,now)
        invalidateStories(p,sub)
        invalidateFeed(p,'sitemap')
    end
    if not string.match(author, '^ghost%-') then
        index('by:'..author, seq)
        index((id == root and 'by-stories:' or 'by-comments:')..author, seq)
        call('HINCRBY', p..'u:'..author, 'accepted', 1)
        if id == root then call('HINCRBY',p..'u:'..author,'stories',1) end
    end
    return seq
end
