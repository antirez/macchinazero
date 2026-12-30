-- Read just the counts and deadlines. No case notes or appeals go to profiles.
local p,now,actor,name,start,size = unpack(ARGV)
now,start,size = tonumber(now),tonumber(start),tonumber(size)
local who,user = p..'u:'..actor,p..'u:'..name
local call,rows = redis.call,{}
if actor == name or barred(p,actor,'',now) or not call('HGET',user,'created') then return '{}' end
local function add(sub)
    if sub ~= '' and (barred(p,actor,sub,now) or not call('ZSCORE',p..'subs',sub)) then return end
    local suffix = sub..':'..name
    local count = call('ZCARD',p..'cases:'..suffix)
    local warnings,ban = cardStatus(p,sub,name,now)
    rows[#rows+1] = {sub=sub,warnings=#warnings,ban=ban,count=count}
end
local more = false
if moderates(who,'') then
    if start == 0 then add('') end
    local subs = call('ZREVRANGE',p..'card-scopes:'..name,start,start+size)
    more = #subs > size
    for i=1,math.min(#subs,size) do add(subs[i]) end
else
    -- Never page through the target's other communities for local staff.
    -- Verify the viewer's grants again in the same snapshot as the counts.
    for i=7,math.min(#ARGV,6+size) do
        if moderates(who,ARGV[i]) then add(ARGV[i]) end
    end
    more = #ARGV > 6+size
end
if #rows == 0 then return '{}' end
return cjson.encode({rows=rows,more=more})
