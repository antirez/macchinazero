-- One bounded snapshot, including the viewer if they are below the cut.
local p,viewer=ARGV[1],ARGV[2]
local call=redis.call
local key=p..'miniere:1:elo'
local rows={}
local function add(rank,name,elo)
    local w,d,l=unpack(call('HMGET',p..'u:'..name,'mine_w','mine_d','mine_l'))
    rows[#rows+1]={rank,name,elo,w or 0,d or 0,l or 0}
end
local top=call('ZREVRANGE',key,0,49,'WITHSCORES')
for i=1,#top,2 do add((i+1)/2,top[i],top[i+1]) end
if viewer~='' and #rows==50 then
    local index=call('ZRANK',key,viewer)
    if index then
        local rank=call('ZCARD',key)-index
        if rank>#rows then add(rank,viewer,call('ZSCORE',key,viewer)) end
    end
end
return rows
