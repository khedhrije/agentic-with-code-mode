package seed

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"time"
)

// Row types used only for generation (plain Go values, no DB tags).

type genCustomer struct {
	id        int64
	firstName string
	lastName  string
	email     string
	phone     string
	city      string
	country   string
	segment   string
	isActive  bool
	createdAt time.Time
}

type genProduct struct {
	id        int64
	sku       string
	name      string
	category  string
	unitPrice float64
	stock     int
	isActive  bool
}

type genOrder struct {
	id          int64
	customerID  int64
	status      string
	totalAmount float64
	currency    string
	channel     string
	note        string
	placedAt    time.Time
	shippedAt   any
	deliveredAt any
}

type genItem struct {
	id        int64
	orderID   int64
	productID int64
	quantity  int
	unitPrice float64
	lineTotal float64
}

type genEvent struct {
	id        int64
	orderID   int64
	eventType string
	payload   []byte
	createdAt time.Time
}

type genTicket struct {
	id         int64
	customerID int64
	orderID    any
	subject    string
	body       string
	status     string
	priority   string
	assignee   string
	createdAt  time.Time
	updatedAt  time.Time
	resolvedAt any
}

type genTicketMsg struct {
	id        int64
	ticketID  int64
	author    string
	body      string
	createdAt time.Time
}

type genInvoice struct {
	id       int64
	orderID  int64
	number   string
	amount   float64
	tax      float64
	status   string
	issuedAt time.Time
	dueAt    time.Time
	paidAt   any
}

type genPayment struct {
	id        int64
	invoiceID int64
	amount    float64
	method    string
	status    string
	createdAt time.Time
}

type genRefund struct {
	id        int64
	orderID   int64
	amount    float64
	reason    string
	createdAt time.Time
}

// Static demo data -------------------------------------------------------

var firstNames = []string{
	"Marie", "Jean", "Pierre", "Sophie", "Lucas", "Emma", "Louis", "Chloe",
	"Hugo", "Lea", "Nathan", "Camille", "Theo", "Manon", "Antoine", "Julie",
	"Maxime", "Pauline", "Alexandre", "Emilie", "Nicolas", "Sarah", "Julien",
	"Laura", "Romain", "Celine", "Vincent", "Amandine", "Olivier", "Nathalie",
}

var lastNames = []string{
	"Martin", "Bernard", "Dubois", "Thomas", "Robert", "Richard", "Petit",
	"Durand", "Leroy", "Moreau", "Simon", "Laurent", "Lefevre", "Michel",
	"Garcia", "David", "Bertrand", "Roux", "Fontaine", "Fournier", "Morel",
	"Girard", "Andre", "Mercier", "Dupont", "Lambert", "Bonnet", "Rousseau",
}

var cities = []string{
	"Paris", "Lyon", "Marseille", "Toulouse", "Nice", "Nantes", "Montpellier",
	"Strasbourg", "Bordeaux", "Lille", "Rennes", "Reims", "Grenoble", "Dijon",
	"Angers", "Clermont-Ferrand", "Avignon", "Le Havre", "Saint-Etienne", "Tours",
}

var agents = []string{"amelie.d", "thomas.r", "karim.b", "sofia.l", "julie.m", "bruno.p"}

var productCatalog = map[string][]string{
	"papeterie": {
		"Ramette A4", "Cahier A5", "Carnet de notes", "Bloc-notes",
		"Classeur a anneaux", "Agenda hebdomadaire", "Enveloppe DL", "Cartouche d'encre",
	},
	"bureautique": {
		"Agrafeuse", "Perforatrice", "Calculatrice de bureau", "Massicot compact",
		"Plastifieuse", "Ouvre-lettres", "Poinconeuse",
	},
	"informatique": {
		"Clavier sans fil", "Souris ergonomique", "Ecran 24 pouces",
		"Station d'accueil USB-C", "Casque audio", "Webcam HD", "Cable HDMI 2m", "Cle USB 64 Go",
	},
	"mobilier": {
		"Chaise de bureau", "Bureau assis-debout", "Caisson a roulettes",
		"Lampe de bureau LED", "Paravent acoustique", "Table de reunion",
	},
	"ergonomie": {
		"Repose-poignet", "Repose-pieds reglable", "Bras d'ecran",
		"Tapis de souris XL", "Filtre anti-lumiere bleue",
	},
	"fournitures": {
		"Gomme blanche", "Taille-crayon", "Regle 30 cm", "Colle baton",
		"Scotch transparent", "Marqueur permanent", "Surligneur pastel",
	},
}

var productAdjectives = []string{
	"Ergonomique", "Compact", "Premium", "Classique", "Pro", "Deluxe",
	"Portable", "Renforce", "Ecologique", "Haute capacite",
}

var orderNotes = []string{
	"", "", "", "", "", "", "", "", "", "",
	"Livraison express demandee", "Cadeau, emballage soigne",
	"Client fidele, soigner le colis", "A livrer avant vendredi",
	"Commande pro urgente", "Livraison en point relais",
}

var ticketSubjects = []string{
	"Colis non recu", "Demande de remboursement", "Erreur de facturation",
	"Produit defectueux", "Retard de livraison", "Question sur un devis",
	"Modification de commande", "Probleme de paiement",
	"Demande d'avis de livraison", "Article manquant dans le colis",
}

var ticketBodies = []string{
	"Bonjour, ma commande n'est toujours pas arrivee alors que la livraison etait prevue il y a une semaine. Pouvez-vous verifier ?",
	"Bonjour, je souhaiterais etre rembourse pour cet achat, le produit ne correspond pas a la description.",
	"Bonjour, le montant facture ne correspond pas au total de ma commande. Merci de corriger.",
	"Bonjour, l'article recu ne fonctionne pas. Je demande un echange rapide.",
	"Bonjour, ou en est ma livraison ? Le suivi ne bouge pas depuis plusieurs jours.",
	"Bonjour, pourriez-vous me faire un devis pour une commande de 25 postes ?",
	"Bonjour, je voudrais modifier l'adresse de livraison de ma commande passee ce matin.",
	"Bonjour, mon paiement a ete refuse alors que le solde est suffisant. Merci de votre aide.",
	"Bonjour, pouvez-vous me transmettre un avis de livraison PDF pour ma comptabilite ?",
	"Bonjour, il manque un article dans le colis recu hier. Que faire ?",
}

var agentReplies = []string{
	"Bonjour, nous prenons en charge votre demande et revenons vers vous rapidement.",
	"Votre dossier a ete transmis au service logistique, vous serez informe sous 24h.",
	"Le remboursement a ete initie, comptez 3 a 5 jours ouvrables.",
	"Nous avons expedie un colis de remplacement, le suivi arrive par email.",
	"Le transporteur confirme la livraison pour demain avant 13h.",
	"Nous avons regularise la facture, un nouveau document est disponible.",
	"Merci pour ces precisions, la modification est enregistree.",
	"Un retour etant prevu, l'etiquette prepayee vous sera envoyee aujourd'hui.",
}

var customerReplies = []string{
	"Merci pour votre retour.",
	"Toujours rien recu aujourd'hui, malgres vos indications.",
	"Le colis est arrive endommage, photos a l'appui si besoin.",
	"Je confirme, tout est en ordre desormais. Merci.",
	"Pouvez-vous me tenir informee de l'avancement ?",
}

var refundReasons = []string{
	"produit endommagé", "colis perdu", "erreur de commande",
	"client insatisfait", "garantie",
}

var orderChannels = []string{"web", "web", "web", "web", "store", "store", "phone", "partner"}
var paymentMethods = []string{"card", "card", "card", "transfer", "wallet"}

// Weighted helpers -------------------------------------------------------

func pickWeighted(r *rand.Rand, table []string, weights []int) string {
	total := 0
	for _, w := range weights {
		total += w
	}
	v := r.Intn(total)
	for i, w := range weights {
		if v < w {
			return table[i]
		}
		v -= w
	}
	return table[len(table)-1]
}

// order status weights: the demo mix.
var orderStatuses = []string{"pending", "paid", "shipped", "delivered", "cancelled", "refunded"}
var orderStatusWeights = []int{5, 12, 10, 55, 8, 10}

var ticketStatusesW = []string{"open", "pending", "resolved", "closed"}
var ticketStatusWeights = []int{30, 25, 30, 15}

var ticketPrioritiesW = []string{"low", "normal", "high", "urgent"}
var ticketPriorityWeights = []int{15, 55, 22, 8}

func randTimeBetween(r *rand.Rand, from, to time.Time) time.Time {
	span := to.Sub(from)
	if span <= 0 {
		return from
	}
	return from.Add(time.Duration(r.Int63n(int64(span))))
}

func round2(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		// Generation data is always marshalable.
		return []byte("{}")
	}
	return b
}

// Generators -------------------------------------------------------------

func genCustomers(r *rand.Rand) []genCustomer {
	out := make([]genCustomer, nCustomers)
	now := time.Now()
	for i := range out {
		first := firstNames[r.Intn(len(firstNames))]
		last := lastNames[r.Intn(len(lastNames))]
		segment := pickWeighted(r, []string{"retail", "business", "vip"}, []int{70, 22, 8})
		email := fmt.Sprintf("%s.%s%d@example.com", first, last, i+1)
		out[i] = genCustomer{
			id:        int64(i + 1),
			firstName: first,
			lastName:  last,
			email:     email,
			phone:     fmt.Sprintf("06%02d %02d %02d %02d %02d", r.Intn(100), r.Intn(100), r.Intn(100), r.Intn(100), r.Intn(100)),
			city:      cities[r.Intn(len(cities))],
			country:   "FR",
			segment:   segment,
			isActive:  r.Intn(100) >= 8,
			createdAt: randTimeBetween(r, now.AddDate(-3, 0, 0), now),
		}
	}
	return out
}

func genProducts(r *rand.Rand) []genProduct {
	out := make([]genProduct, 0, nProducts)
	id := int64(1)
	prefixes := map[string]string{
		"papeterie": "PAP", "bureautique": "BUR", "informatique": "INF",
		"mobilier": "MOB", "ergonomie": "ERG", "fournitures": "FOU",
	}
	n := 0
	for len(out) < nProducts {
		for category, nouns := range productCatalog {
			for _, noun := range nouns {
				if len(out) >= nProducts {
					break
				}
				name := productAdjectives[n%len(productAdjectives)] + " " + noun
				price := round2(float64(190+r.Intn(88000)) / 100)
				stock := r.Intn(500)
				if r.Intn(100) < 8 { // low-stock candidates
					stock = r.Intn(15)
				}
				out = append(out, genProduct{
					id:        id,
					sku:       fmt.Sprintf("%s-%04d", prefixes[category], id),
					name:      name,
					category:  category,
					unitPrice: price,
					stock:     stock,
					isActive:  r.Intn(100) >= 3,
				})
				id++
				n++
			}
		}
	}
	return out
}

func genOrders(r *rand.Rand, products []genProduct) ([]genOrder, []genItem, []genEvent) {
	orders := make([]genOrder, nOrders)
	items := make([]genItem, 0, nOrders*5)
	events := make([]genEvent, 0, nOrders*5)
	now := time.Now()
	windowStart := now.AddDate(0, -18, 0)

	itemID, eventID := int64(1), int64(1)
	for i := range orders {
		id := int64(i + 1)
		status := pickWeighted(r, orderStatuses, orderStatusWeights)
		placed := randTimeBetween(r, windowStart, now)
		channel := orderChannels[r.Intn(len(orderChannels))]
		note := orderNotes[r.Intn(len(orderNotes))]

		var shippedAt, deliveredAt any
		if status == "shipped" || status == "delivered" || status == "refunded" {
			shippedAt = placed.Add(time.Duration(1+r.Intn(3)) * 24 * time.Hour)
		}
		if status == "delivered" || status == "refunded" {
			deliveredAt = toTime(shippedAt).Add(time.Duration(1+r.Intn(5)) * 24 * time.Hour)
		}

		// Line items.
		nItems := 1 + r.Intn(4)
		total := 0.0
		for j := 0; j < nItems; j++ {
			p := products[r.Intn(len(products))]
			q := 1 + r.Intn(5)
			line := round2(p.unitPrice * float64(q))
			items = append(items, genItem{
				id: itemID, orderID: id, productID: p.id,
				quantity: q, unitPrice: p.unitPrice, lineTotal: line,
			})
			itemID++
			total += line
		}
		total = round2(total)

		orders[i] = genOrder{
			id: id, customerID: int64(1 + r.Intn(nCustomers)), status: status,
			totalAmount: total, currency: "EUR", channel: channel, note: note,
			placedAt: placed, shippedAt: shippedAt, deliveredAt: deliveredAt,
		}

		// Event timeline.
		events = append(events, genEvent{
			id: eventID, orderID: id, eventType: "created",
			payload:   mustJSON(map[string]any{"channel": channel, "total": total}),
			createdAt: placed,
		})
		eventID++

		if status != "pending" {
			paidAt := placed.Add(time.Duration(r.Intn(90)) * time.Minute)
			events = append(events, genEvent{
				id: eventID, orderID: id, eventType: "payment_captured",
				payload:   mustJSON(map[string]any{"amount": total, "method": paymentMethods[r.Intn(len(paymentMethods))]}),
				createdAt: paidAt,
			})
			eventID++

			if status == "shipped" || status == "delivered" || status == "refunded" {
				events = append(events, genEvent{
					id: eventID, orderID: id, eventType: "fulfillment_started",
					payload:   mustJSON(map[string]any{"warehouse": "PAR-1"}),
					createdAt: toTime(shippedAt).Add(-2 * time.Hour),
				})
				eventID++
				events = append(events, genEvent{
					id: eventID, orderID: id, eventType: "shipped",
					payload:   mustJSON(map[string]any{"carrier": "Colissimo", "tracking": fmt.Sprintf("LP%09dFR", id*7)}),
					createdAt: toTime(shippedAt),
				})
				eventID++
			}
			if status == "delivered" || status == "refunded" {
				events = append(events, genEvent{
					id: eventID, orderID: id, eventType: "delivered",
					payload:   mustJSON(map[string]any{"signedBy": "foyer"}),
					createdAt: toTime(deliveredAt),
				})
				eventID++
			}
			if status == "cancelled" {
				events = append(events, genEvent{
					id: eventID, orderID: id, eventType: "cancelled",
					payload:   mustJSON(map[string]any{"reason": "annulation client"}),
					createdAt: placed.Add(time.Duration(1+r.Intn(48)) * time.Hour),
				})
				eventID++
			}
		}
		if status == "refunded" {
			amount := round2(total * float64(50+r.Intn(51)) / 100)
			events = append(events, genEvent{
				id: eventID, orderID: id, eventType: "refund_issued",
				payload:   mustJSON(map[string]any{"amount": amount, "reason": refundReasons[r.Intn(len(refundReasons))]}),
				createdAt: toTime(deliveredAt).Add(time.Duration(1+r.Intn(72)) * time.Hour),
			})
			eventID++
		}
	}
	return orders, items, events
}

func toTime(v any) time.Time {
	if t, ok := v.(time.Time); ok {
		return t
	}
	return time.Now()
}

func genTickets(r *rand.Rand, nOrders int) ([]genTicket, []genTicketMsg) {
	tickets := make([]genTicket, nTickets)
	msgs := make([]genTicketMsg, 0, nTickets*4)
	now := time.Now()

	msgID := int64(1)
	for i := range tickets {
		id := int64(i + 1)
		status := pickWeighted(r, ticketStatusesW, ticketStatusWeights)
		priority := pickWeighted(r, ticketPrioritiesW, ticketPriorityWeights)
		created := randTimeBetween(r, now.AddDate(0, -12, 0), now)

		var orderID any
		if r.Intn(100) < 60 {
			orderID = int64(1 + r.Intn(nOrders))
		}

		subjectIdx := r.Intn(len(ticketSubjects))
		body := ticketBodies[subjectIdx]
		if o, ok := orderID.(int64); ok {
			body = fmt.Sprintf("Bonjour, cela concerne la commande n°%d. %s", o, body)
		}

		var resolvedAt any
		updated := created
		if status == "resolved" || status == "closed" {
			resolved := created.Add(time.Duration(6+r.Intn(96)) * time.Hour)
			resolvedAt = resolved
			updated = resolved
		}

		tickets[i] = genTicket{
			id: id, customerID: int64(1 + r.Intn(nCustomers)), orderID: orderID,
			subject: ticketSubjects[subjectIdx], body: body,
			status: status, priority: priority,
			assignee:  agents[r.Intn(len(agents))],
			createdAt: created, updatedAt: updated, resolvedAt: resolvedAt,
		}

		// Thread: opening customer message, then alternating replies.
		msgs = append(msgs, genTicketMsg{
			id: msgID, ticketID: id, author: "customer", body: body, createdAt: created,
		})
		msgID++

		n := r.Intn(5)
		cur := created
		author := "agent"
		for j := 0; j < n; j++ {
			cur = cur.Add(time.Duration(1+r.Intn(24)) * time.Hour)
			var text string
			if author == "agent" {
				text = agentReplies[r.Intn(len(agentReplies))]
			} else {
				text = customerReplies[r.Intn(len(customerReplies))]
			}
			msgs = append(msgs, genTicketMsg{
				id: msgID, ticketID: id, author: author, body: text, createdAt: cur,
			})
			msgID++
			if author == "agent" {
				author = "customer"
			} else {
				author = "agent"
			}
		}
	}
	return tickets, msgs
}

func genInvoices(r *rand.Rand, orders []genOrder) ([]genInvoice, []genPayment, []genRefund) {
	invoices := make([]genInvoice, 0, 40000)
	payments := make([]genPayment, 0, 42000)
	refunds := make([]genRefund, 0, 6000)

	yearCounters := map[int]int{}
	invID, payID, refID := int64(1), int64(1), int64(1)

	for _, o := range orders {
		switch o.status {
		case "paid", "shipped", "delivered", "refunded":
		default:
			continue
		}

		year := o.placedAt.Year()
		yearCounters[year]++
		amount := round2(o.totalAmount / 1.2)
		tax := round2(o.totalAmount - amount)
		issued := o.placedAt.Add(time.Hour)
		due := issued.Add(30 * 24 * time.Hour)

		status := "paid"
		var paidAt any = issued.Add(time.Duration(2+r.Intn(48)) * time.Hour)
		unpaid := r.Intn(100) < 5
		if unpaid {
			status = "issued"
			paidAt = nil
			if due.Before(time.Now()) {
				status = "overdue"
			}
		}
		if o.status == "refunded" {
			// Refunded orders keep a paid invoice; the payment is refunded.
		}

		invoices = append(invoices, genInvoice{
			id: invID, orderID: o.id,
			number: fmt.Sprintf("FA-%d-%06d", year, yearCounters[year]),
			amount: amount, tax: tax, status: status,
			issuedAt: issued, dueAt: due, paidAt: paidAt,
		})

		payStatus := "succeeded"
		if o.status == "refunded" {
			payStatus = "refunded"
		} else if unpaid {
			payStatus = "failed"
		}
		payAmount := round2(amount + tax)
		payments = append(payments, genPayment{
			id: payID, invoiceID: invID, amount: payAmount,
			method: paymentMethods[r.Intn(len(paymentMethods))],
			status: payStatus, createdAt: issued.Add(5 * time.Minute),
		})
		payID++

		// Some unpaid invoices get a retry that succeeds late.
		if unpaid && r.Intn(3) == 0 {
			payments = append(payments, genPayment{
				id: payID, invoiceID: invID, amount: payAmount,
				method: paymentMethods[r.Intn(len(paymentMethods))],
				status: "succeeded", createdAt: issued.Add(72 * time.Hour),
			})
			payID++
			invoices[len(invoices)-1].status = "paid"
			invoices[len(invoices)-1].paidAt = issued.Add(72 * time.Hour)
		}
		invID++

		if o.status == "refunded" {
			amount := round2(o.totalAmount * float64(50+r.Intn(51)) / 100)
			refunds = append(refunds, genRefund{
				id: refID, orderID: o.id, amount: amount,
				reason:    refundReasons[r.Intn(len(refundReasons))],
				createdAt: toTime(o.deliveredAt).Add(24 * time.Hour),
			})
			refID++
		}
	}
	return invoices, payments, refunds
}
